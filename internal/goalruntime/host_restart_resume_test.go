package goalruntime

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A turn the host's own shutdown cut off keeps its goal active with the
// interruption recorded; the process that recorded it does not continue the
// goal, and the next boot continues it exactly once, telling the agent why.
func TestGoalInterruptedByHostShutdownIsContinuedOnceByTheNextBoot(t *testing.T) {
	r, c, h, goal, _, coord := childWakeRetryFixture(t)
	ctx := context.Background()
	d, err := r.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: goal.GoalID, BoundaryOperationID: "cut-off", HostShutdown: true})
	if err != nil || d.Outcome != seam.GoalBoundaryInterruptedByHostShutdown || d.Reason != seam.GoalBoundaryReasonHostShutdown {
		t.Fatalf("interrupted boundary: %+v %v", d, err)
	}
	view := func(runtime *Runtime) seam.GoalView {
		t.Helper()
		page, err := runtime.ReadGoal(ctx, seam.GoalReadQuery{GoalID: goal.GoalID, PrincipalID: "p", Limit: 1})
		if err != nil || len(page.Goals) != 1 {
			t.Fatalf("read goal: %v", err)
		}
		return page.Goals[0]
	}
	if v := view(r); v.State != seam.GoalActive || v.Blocker != nil {
		t.Fatalf("host shutdown blocked the goal: state=%s blocker=%+v", v.State, v.Blocker)
	}
	time.Sleep(5 * time.Millisecond)
	if started, err := r.CheckInOnParkedGoals(ctx, ctx, c, time.Hour, syntheticChildRoute); err != nil || started != 0 {
		t.Fatalf("the process that was shutting down continued the goal: started=%d err=%v", started, err)
	}

	next := New(goals.NewStore(h, originalTarget{}, nil), nil)
	started, err := next.CheckInOnParkedGoals(ctx, ctx, c, time.Hour, syntheticChildRoute)
	if err != nil || started != 1 {
		t.Fatalf("next boot: started=%d err=%v", started, err)
	}
	wakes, err := c.ReadPendingWakes(ctx, coord.StandingAgentID, coord.ConversationID, 0, 10)
	if err != nil || len(wakes.Wakes) != 1 {
		t.Fatalf("next boot queued %d wakes, want 1: %v", len(wakes.Wakes), err)
	}
	if raw, _ := json.Marshal(wakes.Wakes[0].Input); !strings.Contains(string(raw), seam.GoalHostRestartInput) {
		t.Fatalf("restart wake does not say why it started: %s", raw)
	}
	v := view(next)
	last := v.Continuations[len(v.Continuations)-1]
	if v.State != seam.GoalActive || last.Outcome != seam.GoalBoundaryContinueReady || last.Reason != seam.GoalBoundaryReasonHostRestart {
		t.Fatalf("after resume: state=%s outcome=%s reason=%s", v.State, last.Outcome, last.Reason)
	}
	if started, err = next.CheckInOnParkedGoals(ctx, ctx, c, time.Hour, syntheticChildRoute); err != nil || started != 0 {
		t.Fatalf("goal resumed twice: started=%d err=%v", started, err)
	}
}
