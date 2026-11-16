package dag

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// heldReviewRun saves a run whose task "work" is held by its reviewer's
// rejection, with a task "after" behind the reviewer. The run's parent is
// conversation "parent" of standing agent "agent", with a real transcript so
// the parent lineage is read as in the product. Callers are mapped by
// operation id: op-parent is the parent agent, op-worker the same standing
// agent in a child conversation, op-other an unrelated agent.
func heldReviewRun(t *testing.T) (*Store, *runDoc, seam.SurfaceEndpoint, *strings.Builder) {
	t.Helper()
	ctx := context.Background()
	s, run, reviewed, logs := taskStore("", "a", "b")
	root := t.TempDir()
	h, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	s.homes = h
	endpoint := setupReplayControlFixture(t, s)
	path := filepath.Join(root, "transcripts")
	files, err := conversation.NewTranscriptFiles(path)
	if err != nil {
		t.Fatal(err)
	}
	stamp := time.Now().UTC()
	if err = files.AppendFact(ctx, "parent", "root", conversation.ConversationRoot{StandingAgentID: "agent", CreatedAt: stamp}); err != nil {
		t.Fatal(err)
	}
	if err = files.AppendFact(ctx, "parent", "head", conversation.Head{ConversationID: "parent", HeadID: "head", CommittedAt: stamp}); err != nil {
		t.Fatal(err)
	}
	if err = s.conversations.EnableTranscriptFiles(path); err != nil {
		t.Fatal(err)
	}
	callers := map[seam.OpaqueID]seam.Accepted{"op-parent": {ConversationID: "parent", StandingAgentID: "agent"},
		"op-worker": {ConversationID: "child", StandingAgentID: "agent"}, "op-other": {ConversationID: "elsewhere", StandingAgentID: "other-agent"}}
	s.acceptedCaller = func(_ context.Context, actor seam.LiveControlActor) (seam.Accepted, error) {
		if accepted, ok := callers[actor.OperationID]; ok {
			return accepted, nil
		}
		return seam.Accepted{}, errors.New("no accepted caller")
	}
	run.Principal = string(endpoint.PrincipalID)
	run.Parent = seam.ConversationCoordinate{ConversationID: "parent", StandingAgentID: "agent", HeadID: "head"}
	level := 0
	reviewed.Key, reviewed.Spec.Key, reviewed.State, reviewed.Current = "work", "work", "pending", "work-attempt"
	reviewed.Attempts = []*attemptDoc{{ID: reviewed.Current, State: "completed", Level: &level, ConfigRevision: 1, CreatedAt: now()}}
	reviewed.Pending = &pendingEscalation{ReviewerTaskID: "reviewer", ReviewerAttemptID: "review-attempt", MinLevel: 1}
	reviewer := &taskDoc{ID: "reviewer", Key: "review", Spec: seam.DAGTaskSpec{Key: "review", Reviews: "work"}, State: "pending", Current: "review-attempt",
		Attempts: []*attemptDoc{{ID: "review-attempt", State: "completed", ConfigRevision: 1, CreatedAt: now(), Results: []resultDoc{{ResultID: "review-result", Outcome: string(seam.OutcomeCompleted)}},
			Verdict: &verdictDoc{Decision: seam.DAGVerdictReject, Reasons: "needs better evidence", ReviewedTaskID: reviewed.ID, ReviewedAttemptID: reviewed.Current}}}}
	after := &taskDoc{ID: "after", Key: "after", Spec: seam.DAGTaskSpec{Key: "after", DependsOn: []string{"review"}}, State: "pending"}
	run.CreatedAt, run.State, run.Tasks = now(), "running", []*taskDoc{reviewed, reviewer, after}
	run.Edges = []edgeDoc{{Parent: reviewed.ID, Child: reviewer.ID}, {Parent: reviewer.ID, Child: after.ID}}
	if err = s.insert(run); err != nil {
		t.Fatal(err)
	}
	s.holdAfterRefusal(run.RunID, reviewed.ID)
	return s, run, endpoint, logs
}

// outcome is what a ruling did to the run: the held task, its reviewer, the
// task behind the reviewer, the run, and the ruling recorded on the attempt.
func outcome(t *testing.T, s *Store, runID seam.OpaqueID) (string, *seam.DAGOperatorReceipt) {
	t.Helper()
	var states string
	var receipt *seam.DAGOperatorReceipt
	if err := s.read(runID, func(saved *runDoc) error {
		work := saved.task("t1")
		states = work.State + "/" + saved.task("reviewer").State + "/" + saved.task("after").State + "/" + saved.State
		receipt = work.Attempts[0].Operator
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return states, receipt
}

func agentRuling(run *runDoc, endpoint seam.SurfaceEndpoint, operation seam.OpaqueID, reason string) seam.DAGTaskCommand {
	return seam.DAGTaskCommand{Endpoint: endpoint, CommandID: seam.OpaqueID("command-" + operation), RunID: run.RunID, TaskID: "t1", ExpectedAttemptID: "work-attempt",
		Action: seam.DAGActionAcceptAnyway, Reason: reason, FromAgent: true, Actor: &seam.LiveControlActor{OperationID: operation, ToolCallID: "call", StandingAgentID: "agent"}}
}

// The run's parent agent rules on its own run's review hold with a reason, and
// the run goes on exactly as after the operator's accept. Without a reason, or
// from any other agent, the hold is unchanged.
func TestParentAgentRulesOnItsRunsReviewHold(t *testing.T) {
	ctx := context.Background()
	s, run, endpoint, _ := heldReviewRun(t)
	operatorCmd := seam.DAGTaskCommand{Endpoint: endpoint, CommandID: "operator-command", RunID: run.RunID, TaskID: "t1", ExpectedAttemptID: "work-attempt",
		Action: seam.DAGActionAcceptAnyway, Reason: "checked the fix by hand"}
	if _, err := s.ControlDAG(ctx, operatorCmd); err != nil {
		t.Fatalf("operator accept: %v", err)
	}
	operatorStates, operatorRuling := outcome(t, s, run.RunID)
	if operatorStates != "completed/completed/ready/running" || operatorRuling == nil || operatorRuling.Actor != rulerOperator ||
		operatorRuling.RulingReason != "checked the fix by hand" || operatorRuling.ConversationID != "" {
		t.Fatalf("operator accept: %s %+v", operatorStates, operatorRuling)
	}

	for _, refused := range []struct {
		name, operation, reason, cause string
	}{
		{"parent agent without a reason", "op-parent", "  ", "review_ruling_reason_required"},
		{"worker of the run", "op-worker", "looks fine to me", "review_hold_not_parent"},
		{"unrelated agent", "op-other", "looks fine to me", "review_hold_not_parent"},
	} {
		t.Run(refused.name, func(t *testing.T) {
			s, run, endpoint, _ := heldReviewRun(t)
			_, err := s.reviewHoldControl(ctx, agentRuling(run, endpoint, seam.OpaqueID(refused.operation), refused.reason))
			var typed seam.TypedError
			if !errors.As(err, &typed) || typed.UnderlyingCause.Type != refused.cause {
				t.Fatalf("want %s, got %v", refused.cause, err)
			}
			if states, receipt := outcome(t, s, run.RunID); states != "held/held/pending/held" || receipt != nil {
				t.Fatalf("refusal changed the hold: %s %+v", states, receipt)
			}
		})
	}

	s, run, endpoint, logs := heldReviewRun(t)
	reason := "fixed the contract break and re-ran the integration check"
	if _, err := s.reviewHoldControl(ctx, agentRuling(run, endpoint, "op-parent", reason)); err != nil {
		t.Fatalf("parent agent accept: %v", err)
	}
	states, receipt := outcome(t, s, run.RunID)
	if states != operatorStates {
		t.Fatalf("parent agent accept left %s; the operator's accept left %s", states, operatorStates)
	}
	if receipt == nil || receipt.Action != seam.DAGActionAcceptAnyway || receipt.Actor != rulerParentAgent || receipt.ConversationID != "parent" ||
		receipt.StandingAgentID != "agent" || receipt.RulingReason != reason || receipt.CreatedAt.IsZero() {
		t.Fatalf("recorded ruling: %+v", receipt)
	}
	logged := logs.String()
	if !strings.Contains(logged, "DAG review hold ruled") || !strings.Contains(logged, "ruled_by=parent_agent") || strings.Contains(logged, reason) {
		t.Fatalf("ruling receipt line: %s", logged)
	}
}
