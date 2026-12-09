package goalruntime

import (
	"fmt"
	"sort"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Stop wakes the inbox to record its note while preserving the hold.
func TestStoppedGoalNotifiesInboxWithoutReleasingWork(t *testing.T) {
	f := newWokenChildFixture(t, "1000000")
	got := make(chan seam.GoalChildRelease, 4)
	f.r.OnGoalChildConversationsReleased(func(release seam.GoalChildRelease) { got <- release })
	f.apply("pause", seam.GoalPause)
	if _, _, held, err := f.r.HoldGoalChildConversation(f.ctx, "child-conversation"); err != nil || !held {
		t.Fatalf("paused goal did not hold its child: %v %v", held, err)
	}
	receipt, err := f.r.ApplyGoal(f.ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "stop", Action: seam.GoalStop,
		GoalID: f.goal.GoalID, GoalRevision: f.view().Revision}, f.operator)
	if err != nil {
		t.Fatal(err)
	}
	var release seam.GoalChildRelease
	select {
	case release = <-got:
	case <-time.After(5 * time.Second):
		t.Fatal("stopping the goal did not release its held conversations")
	}
	if release.Ended || release.State != seam.GoalStopped || release.GoalID != f.goal.GoalID || release.ReceiptID == "" ||
		release.ReceiptID != receipt.ReceiptID || fmt.Sprint(release.Conversations) != "[child-conversation]" {
		t.Fatalf("stop released as %+v (stop receipt %s)", release, receipt.ReceiptID)
	}
	if _, state, held, err := f.r.HoldGoalChildConversation(f.ctx, "child-conversation"); err != nil || !held || state != seam.GoalStopped {
		t.Fatalf("stopped child hold: %s %v %v", state, held, err)
	}
	select {
	case again := <-got:
		t.Fatalf("released twice: %+v", again)
	case <-time.After(200 * time.Millisecond):
	}
}

// A conversation two goals' work ran in cannot be given to either goal: its

// usage is unallocated on both, and their coverage reads partial, never complete.
func TestAmbiguousChildConversationIsUnallocated(t *testing.T) {
	f := newWokenChildFixture(t, "1000000")
	other := seam.ConversationCoordinate{ConversationID: "other-goal-conversation", StandingAgentID: "other-lead", HeadID: "h2"}
	spec := seam.GoalSpec{Objective: "another goal", Target: seam.GoalTarget{StandingAgentID: "other-lead", Original: other}}
	second, err := f.r.ApplyGoal(f.ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "create-2", Action: seam.GoalCreate, Spec: &spec}, f.operator)
	if err != nil {
		t.Fatal(err)
	}
	lead2, err := f.capture(seam.GoalExecutionCapture{OperationID: "op-lead-2", StandingAgentID: "other-lead", ConversationID: "other-goal-conversation", WorkRole: "primary"})
	if err != nil || !lead2.Selected || lead2.Snapshot.GoalID != second.GoalID {
		t.Fatalf("second goal's turn: %v %+v", err, lead2)
	}
	if _, found, err := f.r.LinkGoalChildOriginToParentOperation(f.ctx, "op-lead-2", "origin-other-child"); err != nil || !found {
		t.Fatalf("link: %v", err)
	}
	if err = f.r.ActivateGoalChild(f.ctx, lead2.Snapshot, "origin-other-child", func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if reply, err := f.capture(seam.GoalExecutionCapture{OperationID: "op-other-child", StandingAgentID: "helper", ConversationID: "child-conversation", WorkRole: "delegated",
		InheritedParentOperationID: "op-lead-2", InheritedWorkOriginID: "origin-other-child"}); err != nil || !reply.Selected {
		t.Fatalf("second goal's child in the same conversation: %v %+v", err, reply)
	}

	reply, err := f.capture(woken("op-woken", "helper", "child-conversation"))
	if err != nil || reply.Selected || reply.Reason != "child_conversation_ambiguous" {
		t.Fatalf("woken turn in a conversation of two goals: %v %+v", err, reply)
	}
	ids := append([]seam.OpaqueID(nil), reply.UnallocatedGoalIDs...)
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	want := []seam.OpaqueID{f.goal.GoalID, second.GoalID}
	sort.Slice(want, func(i, j int) bool { return want[i] < want[j] })
	if fmt.Sprint(ids) != fmt.Sprint(want) {
		t.Fatalf("unallocated goals %v, want %v", ids, want)
	}
	for _, goal := range ids {
		if err := f.r.RecordUnallocatedUsageAttempt(f.ctx, goal, "attempt-woken", reply.Reason); err != nil {
			t.Fatal(err)
		}
		// Recording it again changes nothing.
		if err := f.r.RecordUnallocatedUsageAttempt(f.ctx, goal, "attempt-woken", reply.Reason); err != nil {
			t.Fatal(err)
		}
	}
	f.usage.views["attempt-woken"] = counted("attempt-woken", 0, 0, 500, 0)
	view := f.view()
	if fmt.Sprint(view.UnallocatedUsageAttemptIDs) != "[attempt-woken]" {
		t.Fatalf("unallocated attempts %v", view.UnallocatedUsageAttemptIDs)
	}
	if o := f.tokens("ambiguous"); o.Coverage != "partial" {
		t.Fatalf("coverage %s with an unallocated request, want partial", o.Coverage)
	}
}
