package goalruntime

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// moveFixture is childWakeRetryFixture with the host's own target resolver, a
// second chat, and the host's Resume kickoff, so a move continues the goal the
// way the app does (continueMovedGoal). The goal waits on a running child job.
func moveFixture(t *testing.T) (*Runtime, *conversation.Store, seam.GoalReceipt, seam.JobRecord, seam.ConversationCoordinate, seam.ConversationCoordinate) {
	t.Helper()
	ctx, root := context.Background(), t.TempDir()
	h, err := homestest.Open(t, root, nil)
	if err != nil {
		t.Fatal(err)
	}
	c := conversation.NewStore(h, nil)
	if err = c.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	chat := func(id seam.OpaqueID) seam.ConversationCoordinate {
		created, err := c.NewConversation(ctx, seam.NewConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: id}, Title: string(id)})
		if err != nil {
			t.Fatal(err)
		}
		return created.Conversation
	}
	first, second := chat("first"), chat("second")
	g := goals.NewStore(h, NewTargetResolver(c), nil)
	spec := seam.GoalSpec{Objective: "wait", Target: seam.GoalTarget{StandingAgentID: first.StandingAgentID, Original: first}}
	goal, err := g.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "create", Action: seam.GoalCreate, Spec: &spec}, seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p", DirectHumanRequest: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = g.CaptureGoalExecution(ctx, seam.GoalExecutionCapture{OperationID: "parent", PrincipalID: "p", StandingAgentID: first.StandingAgentID, ConversationID: first.ConversationID, WorkRole: "primary"}); err != nil {
		t.Fatal(err)
	}
	job := seam.JobRecord{JobTarget: seam.JobTarget{JobID: "job", JobAttemptID: "attempt"}, State: seam.JobTerminal, Outcome: seam.JobSucceeded}
	body, err := json.Marshal(struct {
		Record seam.JobRecord `json:"record"`
	}{Record: job})
	if err != nil {
		t.Fatal(err)
	}
	if err = h.Jobs.Write(jobfiles.Job{ID: "job", Kind: "command", State: jobfiles.StateRunning, Body: body}); err != nil {
		t.Fatal(err)
	}
	if _, found, err := g.LinkGoalChildJobToParentOperation(ctx, "parent", job.JobTarget); err != nil || !found {
		t.Fatalf("link: %v %v", found, err)
	}
	if d, err := g.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: goal.GoalID, BoundaryOperationID: "parent", OutstandingChildWork: []seam.OpaqueID{job.JobID}}); err != nil || d.Outcome != seam.GoalBoundaryAwaitChildren {
		t.Fatalf("await: %+v %v", d, err)
	}
	r := New(g, nil)
	r.SetCommandKickoff(func(ctx context.Context, receipt seam.GoalReceipt, caller seam.GoalCommandContext) error {
		if receipt.Action != seam.GoalResume {
			return nil
		}
		return r.ResumeKickoff(ctx, ctx, c, receipt, caller, syntheticChildRoute)
	})
	return r, c, goal, job, first, second
}

func moveGoal(t *testing.T, r *Runtime, goal seam.OpaqueID, to seam.ConversationCoordinate) {
	t.Helper()
	if _, err := r.ApplyGoal(context.Background(), seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: seam.NewOpaqueID(),
		Action: seam.GoalMove, GoalID: goal, MoveTo: to.ConversationID}, seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p", SourceConversationID: to.ConversationID}); err != nil {
		t.Fatalf("move: %v", err)
	}
}

func pendingWakes(t *testing.T, c *conversation.Store, chat seam.ConversationCoordinate) int {
	t.Helper()
	page, err := c.ReadPendingWakes(context.Background(), chat.StandingAgentID, chat.ConversationID, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	return len(page.Wakes)
}

// The operator moves a goal whose background child job is still running; when
// the job ends the goal continues in its new chat, not the one it left.
func TestMovedGoalChildJobEndWakesTheNewChat(t *testing.T) {
	r, c, goal, job, first, second := moveFixture(t)
	moveGoal(t, r, goal.GoalID, second)
	if err := r.ObserveChildJobTerminal(context.Background(), context.Background(), c, job, syntheticChildRoute); err != nil {
		t.Fatalf("job end: %v", err)
	}
	if n := pendingWakes(t, c, second); n != 1 {
		t.Fatalf("new chat wakes = %d, want 1", n)
	}
	if n := pendingWakes(t, c, first); n != 0 {
		t.Fatalf("old chat wakes = %d, want 0", n)
	}
	if err := r.RetryChildJobWakes(context.Background(), context.Background(), c, syntheticChildRoute); err != nil {
		t.Fatalf("recheck: %v", err)
	}
}

// A child wake decided in the old chat, never delivered, then the goal is moved:
// the move's Resume continues the goal in the new chat, so the old wake is
// finished as obsolete (with a receipt) instead of held forever.
func TestMoveFinishesAChildWakeLeftInTheOldChat(t *testing.T) {
	r, c, goal, job, first, second := moveFixture(t)
	ctx := context.Background()
	if _, found, err := r.store.RecordGoalChildJobOutcome(ctx, job.JobTarget, "completed", time.Now()); err != nil || !found {
		t.Fatalf("settle: %v %v", found, err)
	}
	if err := r.store.StartChildJobWake(ctx, goal.GoalID, job.JobTarget); err != nil {
		t.Fatal(err)
	}
	d, err := r.store.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: goal.GoalID, BoundaryCommandID: job.JobID})
	if err != nil || d.Outcome != seam.GoalBoundaryContinueReady || d.Target.Original.ConversationID != first.ConversationID {
		t.Fatalf("old-chat decision: %+v %v", d, err)
	}
	moveGoal(t, r, goal.GoalID, second)
	if n := pendingWakes(t, c, second); n != 1 {
		t.Fatalf("new chat wakes after move = %d, want 1", n)
	}
	err = r.RetryChildJobWakes(ctx, ctx, c, syntheticChildRoute)
	if err != nil {
		t.Fatalf("held wake: %v", err)
	}
	if pending, err := r.store.PendingChildJobWakes(ctx); err != nil || len(pending) != 0 {
		t.Fatalf("obsolete wake still listed: %+v %v", pending, err)
	}
	if n := pendingWakes(t, c, first); n != 0 {
		t.Fatalf("old chat wakes = %d, want 0", n)
	}
}

// A paused goal moved with an undelivered child wake: no Resume runs at the move, so the wake waits (held with
// its plain cause, nothing replayed in the old chat); the operator's Resume continues the goal in the new chat
// and the wake is then finished as obsolete.
func TestPausedMovedGoalChildWakeWaitsForResume(t *testing.T) {
	r, c, goal, job, first, second := moveFixture(t)
	ctx := context.Background()
	if _, found, err := r.store.RecordGoalChildJobOutcome(ctx, job.JobTarget, "completed", time.Now()); err != nil || !found {
		t.Fatalf("settle: %v %v", found, err)
	}
	if err := r.store.StartChildJobWake(ctx, goal.GoalID, job.JobTarget); err != nil {
		t.Fatal(err)
	}
	if _, err := r.store.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: goal.GoalID, BoundaryCommandID: job.JobID}); err != nil {
		t.Fatal(err)
	}
	operator := seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p", SourceConversationID: second.ConversationID}
	if _, err := r.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "pause", Action: seam.GoalPause, GoalID: goal.GoalID}, operator); err != nil {
		t.Fatalf("pause: %v", err)
	}
	moveGoal(t, r, goal.GoalID, second)
	if err := r.RetryChildJobWakes(ctx, ctx, c, syntheticChildRoute); err == nil || !strings.Contains(err.Error(), "waits for the moved goal's next decision") {
		t.Fatalf("paused moved goal's wake: %v", err)
	}
	if pending, err := r.store.PendingChildJobWakes(ctx); err != nil || len(pending) != 1 {
		t.Fatalf("wake should wait for Resume: %+v %v", pending, err)
	}
	if _, err := r.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "resume", Action: seam.GoalResume, GoalID: goal.GoalID}, operator); err != nil {
		t.Fatalf("resume: %v", err)
	}
	if n := pendingWakes(t, c, second); n != 1 {
		t.Fatalf("new chat wakes after Resume = %d, want 1", n)
	}
	if err := r.RetryChildJobWakes(ctx, ctx, c, syntheticChildRoute); err != nil {
		t.Fatalf("recheck after Resume: %v", err)
	}
	if pending, err := r.store.PendingChildJobWakes(ctx); err != nil || len(pending) != 0 {
		t.Fatalf("wake not finished after Resume: %+v %v", pending, err)
	}
	if n := pendingWakes(t, c, first); n != 0 {
		t.Fatalf("old chat wakes = %d, want 0", n)
	}
}
