package goals

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A clean quit while a goal was parked on child work cut no turn, so the
// boot keeps it active for the check-in without spending its one crash
// resume. Other active goals continue once after a clean exit. An unclean
// or unknown previous exit still takes the crash rule.
func TestBootKeepsParkedGoalAfterCleanExit(t *testing.T) {
	ctx, root := context.Background(), t.TempDir()
	h, err := homestest.Open(t, root, nil)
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
			g, err := store.load(r.GoalID)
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
	ready := create("k3", "c3", false)
	prepared, err := store.load(ready)
	if err != nil {
		t.Fatal(err)
	}
	boundary := time.Now().UTC()
	prepared.body.CrashResume = &crashResumeRecord{Count: 1, OwedAt: boundary.Add(-time.Minute)}
	prepared.body.Decisions = append(prepared.body.Decisions, seam.GoalContinuationDecision{
		DecisionID: seam.NewOpaqueID(), GoalID: ready, GoalRevision: prepared.revision(),
		Outcome: seam.GoalBoundaryContinueReady, ContinuationCommand: seam.NewOpaqueID(), RecordedAt: boundary,
	})
	if err := store.save(prepared); err != nil {
		t.Fatal(err)
	}
	count := func(id seam.OpaqueID) int {
		t.Helper()
		g, err := NewStore(h, nil, nil).load(id)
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
	if _, err := MarkInterruptedAtBoot(h, clean, nil); err != nil {
		t.Fatal(err)
	}
	if n := count(parked); n != 0 {
		t.Fatalf("parked goal after a clean exit spent its crash resume: count %d", n)
	}
	if n := count(running); n != 0 {
		t.Fatalf("unparked goal after a clean exit spent its crash resume: count %d", n)
	}
	if n := count(ready); n != 1 {
		t.Fatalf("ready continuation after a clean exit changed its prior crash count: %d", n)
	}
	boot := NewStore(h, nil, nil)
	checkIns, err := boot.DueCheckIns(ctx, time.Now().UTC(), time.Hour)
	if err != nil || len(checkIns) != 2 {
		t.Fatalf("clean boot check-ins = %+v, %v", checkIns, err)
	}
	for _, candidate := range checkIns {
		if candidate.GoalID == parked || !candidate.HostRestart || candidate.Crash {
			t.Fatalf("unexpected clean-boot claim = %+v", candidate)
		}
	}
	g, err := NewStore(h, nil, nil).load(parked)
	if err != nil {
		t.Fatal(err)
	}
	if _, still := parkedSince(g); !still {
		t.Fatalf("parked goal is no longer parked for the check-in")
	}
	if _, err := MarkInterruptedAtBoot(h, PreviousExit{Known: true}, nil); err != nil {
		t.Fatal(err)
	}
	if n := count(parked); n != 1 {
		t.Fatalf("parked goal after an unclean exit: count %d, want the crash rule", n)
	}
}
