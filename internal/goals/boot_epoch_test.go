package goals

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// K3 survey rows 4-5 (gormlin_bugs:266): a restart takes a few seconds and the
// host clock can step back across it, so the previous process's records can
// carry later times than this boot. Whose a record is comes from its boot
// epoch: the orderly-shutdown goal is still continued once, a crash resume
// granted under a clock running ahead is still owed, and a legacy grant ends
// at the first decision this build records.
func TestRestartClaimsOrderedByBootEpochAcrossClockStepBack(t *testing.T) {
	ctx, root := context.Background(), t.TempDir()
	h, err := homestest.Open(t, root, nil)
	if err != nil {
		t.Fatal(err)
	}
	prev := NewStore(h, nil, nil)
	operator := seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p1", DirectHumanRequest: true}
	create := func(cmd, conversation string) seam.OpaqueID {
		t.Helper()
		spec := seam.GoalSpec{Objective: "epoch " + conversation, Steps: []seam.GoalStep{{Text: "one", Status: "pending"}},
			Target: seam.GoalTarget{StandingAgentID: "a1", Original: seam.ConversationCoordinate{ConversationID: seam.OpaqueID(conversation), StandingAgentID: "a1", HeadID: "h1"}}}
		r, err := prev.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: seam.OpaqueID(cmd), Action: seam.GoalCreate, Spec: &spec}, operator)
		if err != nil {
			t.Fatal(err)
		}
		return r.GoalID
	}
	ahead := time.Now().UTC().Add(time.Hour) // the previous process's clock
	edit := func(id seam.OpaqueID, change func(*goal)) {
		t.Helper()
		g, err := prev.load(id)
		if err != nil {
			t.Fatal(err)
		}
		change(g)
		if err := prev.save(g); err != nil {
			t.Fatal(err)
		}
	}
	orderly, crashed, legacy := create("e1", "c1"), create("e2", "c2"), create("e3", "c3")
	edit(orderly, func(g *goal) {
		g.body.Decisions = append(g.body.Decisions, seam.GoalContinuationDecision{DecisionID: seam.NewOpaqueID(),
			Outcome: seam.GoalBoundaryInterruptedByHostShutdown, BootEpoch: prev.epoch, RecordedAt: ahead})
	})
	if _, owed := hostInterrupted(mustLoad(t, prev, orderly), prev.epoch); owed {
		t.Fatal("a process claimed its own shutdown boundary")
	}
	zero := 0
	edit(crashed, func(g *goal) {
		g.body.CrashResume = &crashResumeRecord{Count: 1, OwedAt: ahead, DecisionsAtGrant: &zero}
	})
	edit(legacy, func(g *goal) { g.body.CrashResume = &crashResumeRecord{Count: 1, OwedAt: ahead} })

	// Restart with the clock an hour behind the previous process's.
	if h, err = homestest.Open(t, root, nil); err != nil {
		t.Fatal(err)
	}
	next := NewStore(h, nil, nil)
	for _, id := range []seam.OpaqueID{orderly, crashed, legacy} {
		claim, owed := hostInterrupted(mustLoad(t, next, id), next.epoch)
		if !owed || claim.Crash != (id != orderly) {
			t.Fatalf("goal %s after the clock stepped back: owed=%v claim=%+v", id, owed, claim)
		}
	}
	// The legacy grant (no decisions_at_grant) ends at this build's first decision, whatever its time says.
	g := mustLoad(t, next, legacy)
	g.body.Decisions = append(g.body.Decisions, seam.GoalContinuationDecision{DecisionID: seam.NewOpaqueID(),
		Outcome: seam.GoalBoundaryContinueReady, BootEpoch: next.epoch, RecordedAt: ahead.Add(-2 * time.Hour)})
	if claim, owed := hostInterrupted(g, next.epoch); owed {
		t.Fatalf("legacy crash resume still owed after a stamped decision: %+v", claim)
	}
}

func mustLoad(t *testing.T, s *Store, id seam.OpaqueID) *goal {
	t.Helper()
	g, err := s.load(id)
	if err != nil {
		t.Fatal(err)
	}
	return g
}
