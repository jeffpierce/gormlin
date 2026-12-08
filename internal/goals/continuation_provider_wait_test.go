package goals

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type waitLog struct {
	mu    sync.Mutex
	lines []string
}

func (w *waitLog) Enabled(context.Context, slog.Level) bool { return true }
func (w *waitLog) WithAttrs([]slog.Attr) slog.Handler       { return w }
func (w *waitLog) WithGroup(string) slog.Handler            { return w }
func (w *waitLog) Handle(_ context.Context, r slog.Record) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.lines = append(w.lines, r.Level.String()+" "+r.Message)
	return nil
}
func (w *waitLog) count(line string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := 0
	for _, l := range w.lines {
		if l == line {
			n++
		}
	}
	return n
}

var providerOperator = seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p1", DirectHumanRequest: true}

func providerWaitGoal(t *testing.T) (*Store, *waitLog, seam.GoalReceipt) {
	t.Helper()
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	log := &waitLog{}
	s := NewStore(h, originalTarget{}, slog.New(log))
	spec := seam.GoalSpec{Objective: "finish", Steps: []seam.GoalStep{{Text: "work", Status: seam.GoalStepPending}}, Target: seam.GoalTarget{StandingAgentID: "a1", Original: seam.ConversationCoordinate{ConversationID: "c1", StandingAgentID: "a1", HeadID: "h1"}}}
	created, err := s.ApplyGoal(context.Background(), seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "create", Action: seam.GoalCreate, Spec: &spec}, providerOperator)
	if err != nil {
		t.Fatal(err)
	}
	return s, log, created
}

var overloaded = &seam.GoalTurnFailure{Code: seam.CodeProviderRejected, Cause: "Anthropic was overloaded (overloaded_error)", Transient: true}

func goalState(t *testing.T, s *Store, id seam.OpaqueID) *goal {
	t.Helper()
	g, err := s.load(id)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

// Two identical transient failures in a row do not block the goal: it waits,
// and the host's next try is due after the backoff, not before.
func TestTransientProviderFailuresWaitInsteadOfBlocking(t *testing.T) {
	ctx, t0 := context.Background(), time.Date(2026, 11, 23, 1, 41, 0, 0, time.UTC)
	s, log, goalRec := providerWaitGoal(t)
	first, err := s.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: goalRec.GoalID, BoundaryOperationID: "op1", TurnFailure: overloaded, ObservedAt: t0})
	if err != nil || first.Outcome != seam.GoalBoundaryAwaitProvider || first.ContinuationCommand != "" {
		t.Fatalf("first transient failure: %+v %v", first, err)
	}
	second, err := s.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: goalRec.GoalID, BoundaryOperationID: "op2", TurnFailure: overloaded, ObservedAt: t0.Add(time.Second)})
	if err != nil || second.Outcome != seam.GoalBoundaryAwaitProvider {
		t.Fatalf("second identical transient failure must not block: %+v %v", second, err)
	}
	if g := goalState(t, s, goalRec.GoalID); g.body.State != seam.GoalActive || g.body.Blocker != nil {
		t.Fatalf("goal left active: state %s blocker %+v", g.body.State, g.body.Blocker)
	}
	// The second failure in the run waits 1 m from its own decision.
	due := t0.Add(time.Second + time.Minute)
	if got, ok, err := s.NextCheckIn(ctx, seam.GoalCheckInInterval); err != nil || !ok || !got.Equal(due) {
		t.Fatalf("next try %v %v %v, want %v", got, ok, err, due)
	}
	if list, err := s.DueCheckIns(ctx, due.Add(-time.Second), seam.GoalCheckInInterval); err != nil || len(list) != 0 {
		t.Fatalf("due before the backoff: %+v %v", list, err)
	}
	list, err := s.DueCheckIns(ctx, due, seam.GoalCheckInInterval)
	if err != nil || len(list) != 1 || !list[0].ProviderRetry || list[0].ProviderFailures != 2 || list[0].ProviderCause != overloaded.Cause {
		t.Fatalf("due at the backoff: %+v %v", list, err)
	}
	retry, err := s.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: goalRec.GoalID, BoundaryCommandID: "retry1", CheckIn: true, ObservedAt: due})
	if err != nil || retry.Outcome != seam.GoalBoundaryContinueReady || retry.Reason != seam.GoalBoundaryReasonProviderRetry || retry.ContinuationCommand == "" {
		t.Fatalf("retry boundary: %+v %v", retry, err)
	}
	if list, _ := s.DueCheckIns(ctx, due.Add(time.Hour), seam.GoalCheckInInterval); len(list) != 0 {
		t.Fatalf("a goal with its retry admitted is not due again: %+v", list)
	}
	// The retried turn fails again: the run goes on (3rd failure, 2 m).
	third, err := s.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: goalRec.GoalID, BoundaryOperationID: "op3", TurnFailure: overloaded, ObservedAt: due.Add(time.Second)})
	if err != nil || third.Outcome != seam.GoalBoundaryAwaitProvider {
		t.Fatalf("third: %+v %v", third, err)
	}
	if got, _, _ := s.NextCheckIn(ctx, seam.GoalCheckInInterval); !got.Equal(due.Add(time.Second + 2*time.Minute)) {
		t.Fatalf("third failure waits 2 m, next try %v", got)
	}
	if log.count("WARN goal waiting on the model provider") != 1 || log.count("INFO goal still waiting on the model provider") != 2 {
		t.Fatalf("log lines: %v", log.lines)
	}
}

// A turn that succeeds in between ends the run: the next transient failure is
// the first again, and a different failure never joins it.
func TestProviderWaitRunEndsOnAnyOtherBoundary(t *testing.T) {
	ctx, t0 := context.Background(), time.Date(2026, 11, 23, 1, 41, 0, 0, time.UTC)
	s, _, goalRec := providerWaitGoal(t)
	for i, op := range []seam.OpaqueID{"op1", "op2"} {
		if _, err := s.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: goalRec.GoalID, BoundaryOperationID: op, TurnFailure: overloaded, ObservedAt: t0.Add(time.Duration(i) * time.Second)}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: goalRec.GoalID, BoundaryOperationID: "ok", ObservedAt: t0.Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: goalRec.GoalID, BoundaryOperationID: "op4", TurnFailure: overloaded, ObservedAt: t0.Add(2 * time.Minute)}); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := s.NextCheckIn(ctx, seam.GoalCheckInInterval); !got.Equal(t0.Add(2*time.Minute + 30*time.Second)) {
		t.Fatalf("a success must restart the backoff at 30 s, next try %v", got)
	}
}

// Pause (and Stop) during the wait: nothing is due and nothing is armed.
func TestPauseDuringProviderWaitCancelsIt(t *testing.T) {
	ctx, t0 := context.Background(), time.Date(2026, 11, 23, 1, 41, 0, 0, time.UTC)
	s, _, goalRec := providerWaitGoal(t)
	if _, err := s.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: goalRec.GoalID, BoundaryOperationID: "op1", TurnFailure: overloaded, ObservedAt: t0}); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.NextCheckIn(ctx, seam.GoalCheckInInterval); !ok {
		t.Fatal("the wait is not armed")
	}
	if _, err := s.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "pause", Action: seam.GoalPause, GoalID: goalRec.GoalID}, providerOperator); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.NextCheckIn(ctx, seam.GoalCheckInInterval); ok {
		t.Fatal("a paused goal still has a try armed")
	}
	if list, _ := s.DueCheckIns(ctx, t0.Add(24*time.Hour), seam.GoalCheckInInterval); len(list) != 0 {
		t.Fatalf("a paused goal is due: %+v", list)
	}
	// A retry boundary that was already in flight finds the goal inactive and starts nothing.
	if _, err := s.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: goalRec.GoalID, BoundaryCommandID: "late", CheckIn: true, ObservedAt: t0.Add(time.Minute)}); err != ErrContinuationInactive {
		t.Fatalf("late retry boundary: %v", err)
	}
}

// The backoff steps are 30 s, 1 m, 2 m, 5 m, then 10 m; after 2 h of
// consecutive failures the goal blocks with provider_unavailable and says why.
func TestProviderWaitGivesUpAfterTheCap(t *testing.T) {
	ctx, now := context.Background(), time.Date(2026, 11, 23, 1, 41, 0, 0, time.UTC)
	start := now
	s, log, goalRec := providerWaitGoal(t)
	var waits []time.Duration
	for i := 0; ; i++ {
		d, err := s.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: goalRec.GoalID, BoundaryOperationID: seam.OpaqueID("op" + string(rune('a'+i%26)) + time.Duration(i).String()), TurnFailure: overloaded, ObservedAt: now})
		if err != nil {
			t.Fatal(err)
		}
		if d.Outcome != seam.GoalBoundaryAwaitProvider {
			if d.Reason != seam.GoalBlockerProviderUnavailable || now.Sub(start) < seam.GoalProviderWaitCap {
				t.Fatalf("gave up wrongly: %+v after %v", d, now.Sub(start))
			}
			break
		}
		next, _, _ := s.NextCheckIn(ctx, seam.GoalCheckInInterval)
		waits = append(waits, next.Sub(now))
		now = next
		if _, err := s.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: goalRec.GoalID, BoundaryCommandID: seam.OpaqueID("retry" + time.Duration(i).String()), CheckIn: true, ObservedAt: now}); err != nil {
			t.Fatal(err)
		}
		now = now.Add(time.Second)
		if i > 100 {
			t.Fatal("never gave up")
		}
	}
	want := []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute, 10 * time.Minute}
	for i, w := range want {
		if waits[i] != w {
			t.Fatalf("wait %d = %v, want %v (all %v)", i, waits[i], w, waits)
		}
	}
	g := goalState(t, s, goalRec.GoalID)
	if g.body.State != seam.GoalBlocked || g.body.Blocker == nil || g.body.Blocker.Kind != "provider_unavailable" ||
		!strings.Contains(g.body.Blocker.Cause, "kept failing for 2 hours; resume when it is back") || !strings.Contains(g.body.Blocker.Cause, overloaded.Cause) {
		t.Fatalf("blocker: %s %+v", g.body.State, g.body.Blocker)
	}
	if log.count("WARN goal gave up waiting on the model provider") != 1 {
		t.Fatalf("give-up line: %v", log.lines)
	}
}

// A failure the provider did not call retryable still blocks on its second
// identical occurrence, as before.
func TestNonTransientFailureStillBlocksWhenRepeated(t *testing.T) {
	ctx, t0 := context.Background(), time.Date(2026, 11, 23, 1, 41, 0, 0, time.UTC)
	s, _, goalRec := providerWaitGoal(t)
	hard := &seam.GoalTurnFailure{Code: "ERR-X", Cause: "the request was refused"}
	first, err := s.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: goalRec.GoalID, BoundaryOperationID: "op1", TurnFailure: hard, ObservedAt: t0})
	if err != nil || first.ContinuationCommand == "" {
		t.Fatalf("first: %+v %v", first, err)
	}
	second, err := s.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: goalRec.GoalID, BoundaryOperationID: "op2", TurnFailure: hard, ObservedAt: t0.Add(time.Minute)})
	if err != nil || second.Reason != "repeated_primary_failure" {
		t.Fatalf("second: %+v %v", second, err)
	}
}
