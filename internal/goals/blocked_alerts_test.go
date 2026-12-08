package goals

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Protects the alert identity a blocked goal's one toast and badge count rest
// on: the event id is the toast's delivery key, so it must stay the same while
// the goal stays blocked (a repeated block, another read, a restart) and be new
// for a block after a resume. Resume ends the event.
func TestBlockedGoalAlertIsOnePerBlock(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	h, err := homestest.Open(t, root, nil)
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(h, originalTarget{}, nil)
	operator := seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p1", DirectHumanRequest: true}
	coord := seam.ConversationCoordinate{ConversationID: "c1", StandingAgentID: "a1", HeadID: "h1"}
	spec := seam.GoalSpec{Objective: "synthetic", Target: seam.GoalTarget{StandingAgentID: "a1", Original: coord}}
	created, err := store.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "k1", Action: seam.GoalCreate, Spec: &spec}, operator)
	if err != nil {
		t.Fatal(err)
	}
	apply := func(id seam.OpaqueID, action seam.GoalAction, blocker *seam.GoalBlocker) {
		t.Helper()
		if _, err := store.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: id, Action: action,
			GoalID: created.GoalID, GoalRevision: 1, Blocker: blocker}, operator); err != nil {
			t.Fatalf("%s: %v", action, err)
		}
	}
	one := func(s *Store, want string) seam.AlertEvent {
		t.Helper()
		events := s.BlockedGoalAlerts(ctx)
		if len(events) != 1 || events[0].EventKind != seam.AlertGoalBlocked || events[0].Reason != want || events[0].ConversationID != "c1" {
			t.Fatalf("blocked goal alerts = %+v, want one goal:blocked with cause %q", events, want)
		}
		return events[0]
	}
	if events := store.BlockedGoalAlerts(ctx); len(events) != 0 {
		t.Fatalf("an active goal has alerts %+v", events)
	}
	apply("b1", seam.GoalBlockAction, &seam.GoalBlocker{Kind: "synthetic", Cause: "first cause"})
	first := one(store, "first cause")
	apply("b2", seam.GoalBlockAction, &seam.GoalBlocker{Kind: "synthetic", Cause: "second cause"})
	if again := one(store, "second cause"); again.ID != first.ID {
		t.Fatalf("a repeated block renewed the event: %s then %s", first.ID, again.ID)
	}
	reopened, err := homestest.Open(t, root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if restarted := one(NewStore(reopened, originalTarget{}, nil), "second cause"); restarted.ID != first.ID {
		t.Fatalf("a restart renewed the event: %s then %s", first.ID, restarted.ID)
	}
	apply("r1", seam.GoalResume, nil)
	if events := store.BlockedGoalAlerts(ctx); len(events) != 0 {
		t.Fatalf("a resumed goal still has alerts %+v", events)
	}
	apply("b3", seam.GoalBlockAction, &seam.GoalBlocker{Kind: "synthetic", Cause: "third cause"})
	if next := one(store, "third cause"); next.ID == first.ID {
		t.Fatalf("a block after a resume kept the old event id %s", next.ID)
	}
}
