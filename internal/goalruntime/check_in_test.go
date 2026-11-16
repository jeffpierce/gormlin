package goalruntime

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A goal parked on work that never reports is continued by the check-in timer,
// once per idle interval, and not while it is no longer parked.
func TestParkedGoalIsCheckedInOnAfterTheIdleInterval(t *testing.T) {
	r, c, _, goal, _, coord := childWakeRetryFixture(t)
	ctx := context.Background()
	pending := func() []seam.PendingWake {
		t.Helper()
		page, err := c.ReadPendingWakes(ctx, coord.StandingAgentID, coord.ConversationID, 0, 10)
		if err != nil {
			t.Fatal(err)
		}
		return page.Wakes
	}

	started, err := r.CheckInOnParkedGoals(ctx, ctx, c, time.Hour, syntheticChildRoute)
	if err != nil || started != 0 || len(pending()) != 0 {
		t.Fatalf("a goal idle for less than the interval was checked in on: started=%d wakes=%d err=%v", started, len(pending()), err)
	}

	time.Sleep(5 * time.Millisecond)
	started, err = r.CheckInOnParkedGoals(ctx, ctx, c, time.Millisecond, syntheticChildRoute)
	if err != nil || started != 1 {
		t.Fatalf("idle parked goal: started=%d err=%v", started, err)
	}
	wakes := pending()
	if len(wakes) != 1 {
		t.Fatalf("check-in queued %d wakes, want 1", len(wakes))
	}
	if raw, _ := json.Marshal(wakes[0].Input); !strings.Contains(string(raw), "Goal check-in") {
		t.Fatalf("check-in wake does not say what it is: %s", raw)
	}
	page, err := r.ReadGoal(ctx, seam.GoalReadQuery{GoalID: goal.GoalID, PrincipalID: "p", Limit: 1})
	if err != nil || len(page.Goals) != 1 {
		t.Fatalf("read goal: %v", err)
	}
	view := page.Goals[0]
	last := view.Continuations[len(view.Continuations)-1]
	if view.State != seam.GoalActive || last.Outcome != seam.GoalBoundaryContinueReady || last.Reason != seam.GoalBoundaryReasonCheckIn {
		t.Fatalf("after check-in: state=%s outcome=%s reason=%s", view.State, last.Outcome, last.Reason)
	}

	// The continuation is on its way: the goal is not parked, so nothing more is queued.
	started, err = r.CheckInOnParkedGoals(ctx, ctx, c, time.Millisecond, syntheticChildRoute)
	if err != nil || started != 0 || len(pending()) != 1 {
		t.Fatalf("second check-in while one is queued: started=%d wakes=%d err=%v", started, len(pending()), err)
	}
}

// A paused goal is not checked in on.
func TestCheckInLeavesAGoalThatIsNotActiveAlone(t *testing.T) {
	r, c, _, goal, _, coord := childWakeRetryFixture(t)
	ctx := context.Background()
	if _, err := r.store.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "pause", Action: seam.GoalPause, GoalID: goal.GoalID, GoalRevision: goal.Revision},
		seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p", DirectHumanRequest: true}); err != nil {
		t.Fatalf("pause: %v", err)
	}
	time.Sleep(5 * time.Millisecond)
	started, err := r.CheckInOnParkedGoals(ctx, ctx, c, time.Millisecond, syntheticChildRoute)
	page, readErr := c.ReadPendingWakes(ctx, coord.StandingAgentID, coord.ConversationID, 0, 10)
	if err != nil || readErr != nil || started != 0 || len(page.Wakes) != 0 {
		t.Fatalf("paused goal: started=%d wakes=%d err=%v %v", started, len(page.Wakes), err, readErr)
	}
}
