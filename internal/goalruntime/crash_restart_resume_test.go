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

// Jeff ruled 2026-11-22: a goal cut by a crash resumes once, then blocks. The
// previous process died without recording an orderly-shutdown decision; the
// boot pass keeps the goal active, and the next process's check-in continues
// it exactly once, telling the agent the run ended unexpectedly.
func TestGoalCutByCrashIsContinuedOnceByTheNextBoot(t *testing.T) {
	_, c, h, goal, _, coord := childWakeRetryFixture(t)
	ctx := context.Background()
	if n, err := goals.MarkInterruptedAtBoot(h.Jobs, goals.PreviousExit{}, nil); err != nil || n != 0 {
		t.Fatalf("boot pass blocked the crash-cut goal: n=%d err=%v", n, err)
	}
	time.Sleep(5 * time.Millisecond)
	next := New(goals.NewStore(h, originalTarget{}, nil), nil)
	started, err := next.CheckInOnParkedGoals(ctx, ctx, c, time.Hour, syntheticChildRoute)
	if err != nil || started != 1 {
		t.Fatalf("next boot: started=%d err=%v", started, err)
	}
	wakes, err := c.ReadPendingWakes(ctx, coord.StandingAgentID, coord.ConversationID, 0, 10)
	if err != nil || len(wakes.Wakes) != 1 {
		t.Fatalf("next boot queued %d wakes, want 1: %v", len(wakes.Wakes), err)
	}
	if raw, _ := json.Marshal(wakes.Wakes[0].Input); !strings.Contains(string(raw), "ended unexpectedly (a crash)") {
		t.Fatalf("crash wake does not say why it started: %s", raw)
	}
	page, err := next.ReadGoal(ctx, seam.GoalReadQuery{GoalID: goal.GoalID, PrincipalID: "p", Limit: 1})
	if err != nil || len(page.Goals) != 1 {
		t.Fatalf("read goal: %v", err)
	}
	v := page.Goals[0]
	last := v.Continuations[len(v.Continuations)-1]
	if v.State != seam.GoalActive || last.Outcome != seam.GoalBoundaryContinueReady || last.Reason != seam.GoalBoundaryReasonCrashRestart {
		t.Fatalf("after crash resume: state=%s outcome=%s reason=%s", v.State, last.Outcome, last.Reason)
	}
	if started, err = next.CheckInOnParkedGoals(ctx, ctx, c, time.Hour, syntheticChildRoute); err != nil || started != 0 {
		t.Fatalf("goal resumed twice: started=%d err=%v", started, err)
	}
}
