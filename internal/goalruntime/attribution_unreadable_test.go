package goalruntime

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type unreadableChildSource struct{}

func (unreadableChildSource) ReadGoalChildAttributionSource(context.Context, seam.OpaqueID, seam.OpaqueID) (seam.GoalChildWorkSource, error) {
	return seam.GoalChildWorkSource{}, errors.New("goal_child_admission_missing")
}

type oneChildSource struct{ source seam.GoalChildWorkSource }

func (s oneChildSource) ReadGoalChildAttributionSource(context.Context, seam.OpaqueID, seam.OpaqueID) (seam.GoalChildWorkSource, error) {
	return s.source, nil
}

type noUsageAttempts struct{}

func (noUsageAttempts) AttemptsByOperation(context.Context, seam.OpaqueID) ([]seam.UsageAttemptView, error) {
	return nil, nil
}

// A start re-checks the usage of every subagent. When a subagent's record cannot be read, which is how
// an archived one reads at every start, the check used to open and save the goal to record "incomplete"
// and to mark that subagent's requests unallocated. On 30 Dec 2026 one start did this 1,862 times (130 s)
// and wrote 102 false rows to a stopped goal. A record that cannot be read is not evidence against
// the attribution already recorded, so nothing is written. Evidence that can be read is still recorded.
func TestUnreadableChildEvidenceLeavesTheGoalAlone(t *testing.T) {
	ctx, root := context.Background(), t.TempDir()
	open := func() *goals.Store {
		t.Helper()
		h, err := homestest.Open(t, root, nil)
		if err != nil {
			t.Fatal(err)
		}
		return goals.NewStore(h, originalTarget{}, nil)
	}
	const origin, childOperation = seam.OpaqueID("origin-child"), seam.OpaqueID("op-child")

	// The earlier start: the goal's turn spawned a subagent, and recovery attributed its request.
	first := New(open(), nil)
	created, err := first.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "create", Action: seam.GoalCreate,
		Spec: &seam.GoalSpec{Objective: "ship", Target: seam.GoalTarget{StandingAgentID: "lead",
			Original: seam.ConversationCoordinate{ConversationID: "goal-conversation", StandingAgentID: "lead", HeadID: "h1"}}}},
		seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p1", DirectHumanRequest: true})
	if err != nil {
		t.Fatal(err)
	}
	captured, err := first.CaptureGoalExecution(ctx, seam.GoalExecutionCapture{OperationID: "op-lead", StandingAgentID: "lead", ConversationID: "goal-conversation", WorkRole: "primary"})
	if err != nil || !captured.Selected {
		t.Fatalf("capture the goal's turn: %v %+v", err, captured)
	}
	parent := captured.Snapshot
	if _, found, err := first.LinkGoalChildOriginToParentOperation(ctx, parent.OperationID, origin); err != nil || !found {
		t.Fatalf("link the subagent: %v found=%v", err, found)
	}
	if err = first.ActivateGoalChild(ctx, parent, origin, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	source := seam.GoalChildWorkSource{WorkOriginID: origin, ParentOperationID: parent.OperationID, OperationID: childOperation, PrincipalID: "p1",
		ProducerStandingAgentID: "lead", ConversationID: "child-conversation",
		Target:       seam.ConversationCoordinate{ConversationID: "child-conversation", StandingAgentID: "helper"}, OriginKind: "child"}
	candidate := seam.GoalChildAttributionCandidate{GoalID: created.GoalID, GoalRevision: parent.GoalRevision, PrincipalID: "p1", StandingAgentID: "lead",
		WorkOriginID: origin, ParentOperationID: parent.OperationID, ParentSnapshotValid: true}
	changed, err := first.store.RecordGoalUsageAttributionRepairs(ctx, []seam.GoalUsageAttributionRepair{{Candidate: candidate, Source: source,
		AttemptID: "attempt-child", Disposition: "attributed"}})
	if err != nil || !changed[0] {
		t.Fatalf("the earlier start's recovery attributed the request: changed=%v %v", changed, err)
	}
	read := func(ext string) []byte {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(root, "jobs", "goal", string(created.GoalID)+ext))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	body, history := read(".json"), read(".history")

	// The next start: the subagent's record cannot be read.
	next := New(open(), nil)
	next.childAttributionReader, next.usageOperations = unreadableChildSource{}, noUsageAttempts{}
	page, err := next.store.GoalChildAttributionRecoveryPage(ctx, "", 25)
	if err != nil || len(page.Candidates) != 1 || page.Candidates[0].WorkOriginID != origin || !page.Candidates[0].ParentSnapshotValid {
		t.Fatalf("the start lists the subagent: %v %+v", err, page)
	}
	if _, err = next.reconcileChildAttribution(ctx, page.Candidates[0]); err == nil {
		t.Fatal("the unreadable record was not reported")
	}
	if counts := next.LastAttributionRecovery(); counts.Incomplete != 1 {
		t.Fatalf("incomplete count %d, want 1: %+v", counts.Incomplete, counts)
	}
	if !bytes.Equal(history, read(".history")) || !bytes.Equal(body, read(".json")) {
		t.Fatalf("the start changed the goal for a record it could not read\nbefore: %s\nafter:  %s", history, read(".history"))
	}

	// The same start with the record readable: its observation is still written.
	readable := New(open(), nil)
	readable.childAttributionReader, readable.usageOperations = oneChildSource{source}, noUsageAttempts{}
	page, err = readable.store.GoalChildAttributionRecoveryPage(ctx, "", 25)
	if err != nil || len(page.Candidates) != 1 {
		t.Fatalf("the start lists the subagent: %v %+v", err, page)
	}
	if _, err = readable.reconcileChildAttribution(ctx, page.Candidates[0]); err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(history, read(".history")) || bytes.Equal(body, read(".json")) {
		t.Fatal("a record that can be read is no longer recorded")
	}
}
