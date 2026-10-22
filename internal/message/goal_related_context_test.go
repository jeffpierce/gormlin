package message

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type goalReadPages struct {
	queries []seam.GoalReadQuery
	pages   map[string]seam.GoalReadReply
}

func (r *goalReadPages) ReadGoal(_ context.Context, query seam.GoalReadQuery) (seam.GoalReadReply, error) {
	r.queries = append(r.queries, query)
	return r.pages[query.Cursor], nil
}

func (*goalReadPages) ApplyGoal(context.Context, seam.GoalCommand, seam.GoalCommandContext) (seam.GoalReceipt, error) {
	return seam.GoalReceipt{}, nil
}

func TestRelatedGoalContextUsesExactHostScopeAcrossPages(t *testing.T) {
	target := seam.ConversationCoordinate{ConversationID: "chat", StandingAgentID: "main", HeadID: "head", Generation: 4}
	view := func(id seam.OpaqueID, state seam.GoalState, current seam.ConversationCoordinate) seam.GoalView {
		return seam.GoalView{GoalID: id, Revision: 7, State: state, Target: seam.GoalTarget{PrincipalID: "principal", StandingAgentID: "main", Current: current},
			Spec: seam.GoalSpec{Objective: "retained scope", CompletionCriteria: []string{"criterion"}, Constraints: []string{"constraint"},
				Permissions: []string{"read"}, Budgets: []seam.GoalBudget{{BudgetID: "budget", Kind: seam.GoalBudgetTokens, Limit: "20", Unit: "tokens"}}}}
	}
	wrongTarget := target
	wrongTarget.HeadID = "other-head"
	wrongStanding := view("wrong-standing", seam.GoalPaused, target)
	wrongStanding.Target.StandingAgentID = "other"
	wrongPrincipal := view("wrong-principal", seam.GoalPaused, target)
	wrongPrincipal.Target.PrincipalID = "other"
	reader := &goalReadPages{pages: map[string]seam.GoalReadReply{
		"": {Goals: []seam.GoalView{view("paused", seam.GoalPaused, target), view("done", seam.GoalCompleted, target),
			view("wrong-target", seam.GoalActive, wrongTarget), wrongStanding, wrongPrincipal}, NextCursor: "page-2"},
		"page-2": {Goals: []seam.GoalView{view("blocked", seam.GoalBlocked, target)}},
	}}
	observed := time.Date(2026, 10, 17, 8, 0, 0, 0, time.UTC)
	got, err := readRelatedGoals(context.Background(), reader, "principal", target, observed)
	if err != nil || len(got) != 2 {
		t.Fatalf("readRelatedGoals() = %d goals, %v", len(got), err)
	}
	if len(reader.queries) != 2 || reader.queries[0].PrincipalID != "principal" || reader.queries[0].StandingAgentID != "main" ||
		reader.queries[1].Cursor != "page-2" || reader.queries[0].Limit != 100 ||
		reader.queries[0].Projection != seam.GoalReadCurrent || reader.queries[0].ConversationID != target.ConversationID || !reader.queries[0].ExcludeCompleted {
		t.Fatalf("unexpected host queries: %#v", reader.queries)
	}
	if got[0].GoalID != "paused" || got[1].GoalID != "blocked" || got[0].CurrentTarget != target || got[0].ObservedAt != observed ||
		got[0].Spec.Permissions[0] != "read" || got[0].Spec.Budgets[0].Limit != "20" {
		t.Fatalf("reference projection lost canonical observed scope: %#v", got)
	}
	got[0].Spec.Budgets[0].Limit = "changed"
	if reader.pages[""].Goals[0].Spec.Budgets[0].Limit != "20" {
		t.Fatal("projection aliases mutable authority-owned spec slices")
	}
}

func TestRelatedGoalContextDoesNotSynthesizeFromTextOrSelectedSnapshot(t *testing.T) {
	reader := &goalReadPages{pages: map[string]seam.GoalReadReply{"": {Goals: []seam.GoalView{{GoalID: "mentioned-in-input"}}}}}
	a := &Authority{goals: reader}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	job := &dispatchJob{op: &opState{}, cmd: seam.SendCommand{Input: seam.TextContent("show goal mentioned-in-input")}}
	a.captureRelatedGoalContext(context.Background(), job, log)
	if len(reader.queries) != 0 || len(job.op.relatedGoalContext) != 0 {
		t.Fatal("page text synthesized a host goal reference")
	}
	job.cmd.Origin = &seam.AcceptedOrigin{AttachmentCoordinate: seam.AttachmentCoordinate{Endpoint: seam.SurfaceEndpoint{PrincipalID: "principal"}}}
	job.op.goalExecution = &seam.GoalExecutionSnapshot{GoalID: "selected"}
	job.op.relatedGoalContextRead = false
	a.captureRelatedGoalContext(context.Background(), job, log)
	if len(reader.queries) != 0 || len(job.op.relatedGoalContext) != 0 {
		t.Fatal("selected execution snapshot received unrelated reference context")
	}
}

func TestRelatedGoalReferenceIsTurnLocalNotSystemPrefix(t *testing.T) {
	observed := time.Date(2026, 10, 20, 16, 0, 0, 0, time.UTC)
	goals := []seam.GoalReferenceContext{{GoalID: "goal-a", Revision: 3, State: seam.GoalPaused, ObservedAt: observed}}
	op := &opState{relatedGoalContext: cloneRelatedGoalContexts(goals)}
	job := &dispatchJob{op: op}
	req := seam.DispatchRequest{RelatedGoalContext: cloneRelatedGoalContexts(goals)}
	job.setHarnessKeyframe(&req, "current keyframe stamp")
	appendRelatedGoalPrompt(job, &req)

	exact := provider.RelatedGoalContextInstructions(goals)
	if !strings.Contains(req.Keyframe, exact) || req.RelatedGoalContext != nil {
		t.Fatalf("reference was not placed in the current keyframe or remained on provider view: %+v", req)
	}
	if strings.Contains(provider.HostContextInstructions(req), "GORMLIN_RELATED_GOAL_REFERENCE_BEGIN") {
		t.Fatal("timestamped related-goal reference still churns the provider system prefix")
	}
	if len(op.relatedGoalContext) != 1 || op.relatedGoalContext[0].ObservedAt != observed {
		t.Fatal("detached provider projection changed the accepted operation snapshot")
	}
	// A later accepted turn can observe the same goal at a different time while
	// keeping its system/developer prefix independent of that observation.
	later := seam.DispatchRequest{RelatedGoalContext: cloneRelatedGoalContexts(goals)}
	later.RelatedGoalContext[0].ObservedAt = observed.Add(time.Minute)
	appendRelatedGoalPrompt(&dispatchJob{op: &opState{}}, &later)
	if got := provider.HostContextInstructions(later); got != provider.HostContextInstructions(req) {
		t.Fatalf("observed_at changed stable system context: %q != %q", got, provider.HostContextInstructions(req))
	}
}

func TestPolicyRestoreAppendsMissingRelatedGoalAfterWorkingTailOnce(t *testing.T) {
	observed := time.Date(2026, 10, 20, 16, 0, 0, 0, time.UTC)
	goals := []seam.GoalReferenceContext{{GoalID: "goal-a", Revision: 3, State: seam.GoalBlocked, ObservedAt: observed}}
	addition := "\n\n" + provider.RelatedGoalContextInstructions(goals)
	job := &dispatchJob{binding: seam.BindingCoordinate{ExecutionMode: seam.ExecutionModeOrdinary},
		keyframe: &harnessKeyframeParts{stamp: "already-sent bytes", sent: true,
			appends: []seam.HostPromptAppend{{AfterSequence: 2, Text: "prior host metadata"}}}}
	req := seam.DispatchRequest{Keyframe: "already-sent bytes", RelatedGoalContext: cloneRelatedGoalContexts(goals),
		WorkingTurns:      &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{{Sequence: 0}, {Sequence: 7}}},
		HostPromptAppends: cloneHostPromptAppends(job.keyframe.appends)}
	appendRelatedGoalPrompt(job, &req)
	if req.Keyframe != "already-sent bytes" || req.RelatedGoalContext != nil || len(req.HostPromptAppends) != 2 ||
		req.HostPromptAppends[0].Text != "prior host metadata" || req.HostPromptAppends[1] != (seam.HostPromptAppend{AfterSequence: 7, Text: addition}) {
		t.Fatalf("restore did not preserve the sent frame and append at the current tail: %+v", req)
	}
	prepared := seam.DispatchRequest{Keyframe: "already-sent bytes", RelatedGoalContext: cloneRelatedGoalContexts(goals),
		WorkingTurns: req.WorkingTurns, HostPromptAppends: []seam.HostPromptAppend{{AfterSequence: 2, Text: "prior host metadata"}}}
	appendRelatedGoalPrompt(job, &prepared)
	if len(prepared.HostPromptAppends) != 2 || prepared.HostPromptAppends[1] != req.HostPromptAppends[1] {
		t.Fatalf("pending restore duplicated or lost appended metadata: %+v", prepared.HostPromptAppends)
	}

	alreadySent := &dispatchJob{keyframe: &harnessKeyframeParts{stamp: "sent keyframe with related context", sent: true,
		relatedGoalContextAppended: true}}
	alreadySentReq := seam.DispatchRequest{Keyframe: alreadySent.keyframe.stamp, RelatedGoalContext: cloneRelatedGoalContexts(goals)}
	appendRelatedGoalPrompt(alreadySent, &alreadySentReq)
	if alreadySentReq.Keyframe != alreadySent.keyframe.stamp || len(alreadySentReq.HostPromptAppends) != 0 || alreadySentReq.RelatedGoalContext != nil {
		t.Fatalf("restore repeated related context already captured in immutable keyframe: %+v", alreadySentReq)
	}
}
