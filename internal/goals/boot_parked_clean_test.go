package goals

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A clean quit while a goal was parked on child work cut no turn, so the
// boot keeps it active for the check-in without spending its one crash
// resume. An unclean or unknown previous exit, or a goal that was not
// parked, still takes the crash rule.
func TestBootKeepsParkedGoalAfterCleanExit(t *testing.T) {
	ctx, root := context.Background(), t.TempDir()
	h, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(h, nil, nil)
	operator := seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p1", DirectHumanRequest: true}
	create := func(cmd, conversation string, parked bool) seam.OpaqueID {
		t.Helper()
		spec := seam.GoalSpec{Objective: "ship " + conversation, Steps: []seam.GoalStep{{Text: "one", Status: "pending"}},
			Target: seam.GoalTarget{StandingAgentID: "a1", Original: seam.ConversationCoordinate{ConversationID: seam.OpaqueID(conversation), StandingAgentID: "a1", HeadID: "h1"}}}
		r, err := store.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: seam.OpaqueID(cmd), Action: seam.GoalCreate, Spec: &spec}, operator)
		if err != nil {
			t.Fatalf("create %s: %v", cmd, err)
		}
		if parked {
			g, err := store.loadShared(r.GoalID)
			if err != nil {
				t.Fatal(err)
			}
			g.body.Decisions = append(g.body.Decisions, seam.GoalContinuationDecision{DecisionID: seam.NewOpaqueID(),
				Outcome: seam.GoalBoundaryAwaitChildren, RecordedAt: time.Now().UTC()})
			if err := store.save(g); err != nil {
				t.Fatal(err)
			}
		}
		return r.GoalID
	}
	parked, running := create("k1", "c1", true), create("k2", "c2", false)
	count := func(id seam.OpaqueID) int {
		t.Helper()
		g, err := NewStore(h, nil, nil).loadShared(id)
		if err != nil {
			t.Fatal(err)
		}
		if g.body.State != seam.GoalActive {
			t.Fatalf("goal %s state %s, want active", id, g.body.State)
		}
		if g.body.CrashResume == nil {
			return 0
		}
		return g.body.CrashResume.Count
	}
	clean := PreviousExit{Known: true, Clean: true, RestartRequested: true, SessionID: "s0"}
	if _, err := MarkInterruptedAtBoot(h.Jobs, clean, nil); err != nil {
		t.Fatal(err)
	}
	if n := count(parked); n != 0 {
		t.Fatalf("parked goal after a clean exit spent its crash resume: count %d", n)
	}
	if n := count(running); n != 1 {
		t.Fatalf("unparked goal after a clean exit with no host-shutdown decision: count %d, want the crash rule", n)
	}
	g, err := NewStore(h, nil, nil).loadShared(parked)
	if err != nil {
		t.Fatal(err)
	}
	if _, still := parkedSince(g); !still {
		t.Fatalf("parked goal is no longer parked for the check-in")
	}
	if _, err := MarkInterruptedAtBoot(h.Jobs, PreviousExit{Known: true}, nil); err != nil {
		t.Fatal(err)
	}
	if n := count(parked); n != 1 {
		t.Fatalf("parked goal after an unclean exit: count %d, want the crash rule", n)
	}
}
