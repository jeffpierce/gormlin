package goals

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func lockTestStore(t *testing.T, log *slog.Logger) *Store {
	t.Helper()
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return NewStore(h, originalTarget{}, log)
}

func lockTestCreate(t *testing.T, s *Store, conversation string) seam.GoalReceipt {
	t.Helper()
	spec := seam.GoalSpec{Objective: "goal " + conversation, Steps: []seam.GoalStep{{Text: "one", Status: seam.GoalStepPending}},
		Target: seam.GoalTarget{StandingAgentID: "agent", Original: seam.ConversationCoordinate{ConversationID: seam.OpaqueID(conversation), StandingAgentID: "agent", HeadID: "h"}}}
	r, err := s.ApplyGoal(context.Background(), seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: seam.NewOpaqueID(), Action: seam.GoalCreate, Spec: &spec},
		seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p", DirectHumanRequest: true})
	if err != nil {
		t.Fatalf("create %s: %v", conversation, err)
	}
	return r
}

func within(t *testing.T, what string, limit time.Duration, fn func() error) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- fn() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	case <-time.After(limit):
		t.Fatalf("%s waited %s: it queued behind another goal's writer", what, limit)
	}
}

// A slow write of goal A holds A's lock. Pause, resume and the boundary of goal B, a list read, a read of A by id
// and the reads Stop makes all finish while A's writer is still stuck; only another writer of A waits for it.
func TestSlowWriteOfOneGoalDoesNotDelayAnotherGoalOrReads(t *testing.T) {
	ctx := context.Background()
	s := lockTestStore(t, nil)
	a, b := lockTestCreate(t, s, "conv-a"), lockTestCreate(t, s, "conv-b")
	operator := seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p", DirectHumanRequest: true}
	apply := func(action seam.GoalAction, id seam.OpaqueID, rev uint64) (seam.GoalReceipt, error) {
		return s.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: seam.NewOpaqueID(), Action: action, GoalID: id, GoalRevision: rev}, operator)
	}

	unlockA := s.lockGoal(a.GoalID, "test: a slow write of goal A")
	var paused seam.GoalReceipt
	within(t, "pause of goal B", 3*time.Second, func() (err error) { paused, err = apply(seam.GoalPause, b.GoalID, b.Revision); return })
	within(t, "resume of goal B", 3*time.Second, func() (err error) { _, err = apply(seam.GoalResume, b.GoalID, paused.Revision); return })
	within(t, "boundary of goal B", 3*time.Second, func() error {
		_, err := s.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: b.GoalID, BoundaryOperationID: "op-b"})
		return err
	})
	within(t, "list read", 3*time.Second, func() error {
		page, err := s.ReadGoal(ctx, seam.GoalReadQuery{StandingAgentID: "agent"})
		if err == nil && len(page.Goals) != 2 {
			err = fmt.Errorf("list returned %d goals, want 2", len(page.Goals))
		}
		return err
	})
	within(t, "read of the busy goal by id", 3*time.Second, func() error {
		page, err := s.ReadGoal(ctx, seam.GoalReadQuery{GoalID: a.GoalID, Limit: 1})
		if err == nil && (len(page.Goals) != 1 || page.Goals[0].GoalID != a.GoalID) {
			err = fmt.Errorf("by-id read returned %+v", page.Goals)
		}
		return err
	})
	within(t, "children read Stop makes", 3*time.Second, func() error { _, err := s.OutstandingChildJobsOf(ctx, a.GoalID); return err })
	within(t, "work evidence read", 3*time.Second, func() error { _, err := s.ReadGoalWorkEvidence(ctx, "p", a.GoalID); return err })

	// Another writer of A does wait, and goes through once the first is done.
	pausedA := make(chan error, 1)
	go func() { _, err := apply(seam.GoalPause, a.GoalID, a.Revision); pausedA <- err }()
	select {
	case err := <-pausedA:
		t.Fatalf("a second writer of goal A did not wait for the first (err=%v)", err)
	case <-time.After(200 * time.Millisecond):
	}
	unlockA()
	select {
	case err := <-pausedA:
		if err != nil {
			t.Fatalf("pause of A after the writer finished: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("pause of A never ran after the writer released the lock")
	}
	s.locks.mu.Lock()
	left := len(s.locks.byKey)
	s.locks.mu.Unlock()
	if left != 0 {
		t.Fatalf("%d lock entries are left after every holder released", left)
	}
}

// Many writers of one goal, each changing a different list, lose nothing: the final file holds every record.
func TestConcurrentWritersOfOneGoalLoseNothing(t *testing.T) {
	ctx := context.Background()
	s := lockTestStore(t, nil)
	g := lockTestCreate(t, s, "conv")
	const n = 24
	var wg sync.WaitGroup
	errs := make(chan error, 2*n)
	for i := 0; i < n; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			errs <- s.AppendEfficiencyAssessment(ctx, seam.GoalEfficiencyAssessment{GoalID: g.GoalID, AssessmentID: seam.OpaqueID(fmt.Sprintf("as-%d", i)), CreatedAt: time.Now()})
		}()
		go func() {
			defer wg.Done()
			errs <- s.RecordGoalCancellation(ctx, seam.GoalCancellationObservation{GoalID: g.GoalID, OperationID: seam.OpaqueID(fmt.Sprintf("op-%d", i)), State: "requested"})
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.load(g.GoalID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.body.Assessments) != n || len(got.body.Cancellations) != n {
		t.Fatalf("assessments %d, cancellations %d; want %d each (a write was lost)", len(got.body.Assessments), len(got.body.Cancellations), n)
	}
}

// The restart claim on a goal is taken once: concurrent boundary evaluations for it make one continuation.
func TestHostRestartClaimIsTakenOnceUnderConcurrency(t *testing.T) {
	ctx := context.Background()
	s := lockTestStore(t, nil)
	g := lockTestCreate(t, s, "conv")
	unlock := s.lockGoal(g.GoalID, "test setup")
	loaded, err := s.load(g.GoalID)
	if err != nil {
		t.Fatal(err)
	}
	loaded.body.Decisions = append(loaded.body.Decisions, seam.GoalContinuationDecision{DecisionID: seam.NewOpaqueID(),
		Outcome: seam.GoalBoundaryInterruptedByHostShutdown, RecordedAt: time.Now().UTC().Add(-time.Minute)})
	if err = s.save(loaded); err != nil {
		t.Fatal(err)
	}
	unlock()
	due, err := s.DueCheckIns(ctx, time.Now(), time.Hour)
	if err != nil || len(due) != 1 || !due[0].HostRestart {
		t.Fatalf("due before the claim: %+v %v", due, err)
	}
	const n = 8
	results := make(chan error, n)
	for i := 0; i < n; i++ {
		go func() {
			_, err := s.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: g.GoalID, BoundaryOperationID: seam.NewOpaqueID(), HostRestart: true})
			results <- err
		}()
	}
	made, inactive := 0, 0
	for i := 0; i < n; i++ {
		switch err := <-results; {
		case err == nil:
			made++
		case errors.Is(err, ErrContinuationInactive):
			inactive++
		default:
			t.Fatal(err)
		}
	}
	if made != 1 || inactive != n-1 {
		t.Fatalf("%d continuations made, %d refused; want exactly one", made, inactive)
	}
	if due, err = s.DueCheckIns(ctx, time.Now(), time.Hour); err != nil || len(due) != 0 {
		t.Fatalf("due after the claim: %+v %v", due, err)
	}
}

// Agents racing to create a goal for one conversation make one goal; the rest are told it exists.
func TestConcurrentAgentCreatesForOneConversationMakeOneGoal(t *testing.T) {
	ctx := context.Background()
	s := lockTestStore(t, nil)
	agent := seam.GoalCommandContext{Actor: seam.GoalActorPrimaryAgent, PrincipalID: "p", DirectHumanRequest: true, SourceHumanMessageID: "human"}
	spec := seam.GoalSpec{Objective: "race", Target: seam.GoalTarget{StandingAgentID: "agent", Original: seam.ConversationCoordinate{ConversationID: "conv", StandingAgentID: "agent", HeadID: "h"}}}
	const n = 8
	results := make(chan error, n)
	for i := 0; i < n; i++ {
		go func() {
			sp := spec
			_, err := s.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: seam.NewOpaqueID(), Action: seam.GoalCreate, Spec: &sp}, agent)
			results <- err
		}()
	}
	created, refused := 0, 0
	for i := 0; i < n; i++ {
		var typed seam.TypedError
		switch err := <-results; {
		case err == nil:
			created++
		case errors.As(err, &typed) && typed.Code == seam.CodeGoalActiveExists:
			refused++
		default:
			t.Fatal(err)
		}
	}
	if created != 1 || refused != n-1 {
		t.Fatalf("%d goals created, %d refused; want exactly one goal", created, refused)
	}
}

// An inbox item is bound to one decision however many bind it at once.
func TestInboxItemBindingIsReservedOnce(t *testing.T) {
	o := newOpMemory()
	const n = 16
	taken := make(chan bool, n)
	for i := 0; i < n; i++ {
		go func() {
			_, was := o.reserveBinding(inboxBinding{GoalID: "g", DecisionID: seam.OpaqueID(fmt.Sprintf("d-%d", i)), InboxItemID: "item"})
			taken <- was
		}()
	}
	won := 0
	for i := 0; i < n; i++ {
		if !<-taken {
			won++
		}
	}
	if won != 1 {
		t.Fatalf("%d reservations won the item; want 1", won)
	}
}
