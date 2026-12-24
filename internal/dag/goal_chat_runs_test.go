package dag

import (
	"context"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Protects gormlin_bugs:198: the agent started a run in the goal's chat while the goal was paused. After the
// Resume the goal did not see it and started one paid turn after another until the run was tagged by hand.
func TestGoalWaitsForTheRunItsAgentStartedWhileItWasPaused(t *testing.T) {
	h, err := openDAGTestHomes(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := &Store{homes: h, log: slog.New(slog.DiscardHandler)}
	add := func(id, chat seam.OpaqueID, caller, state string) {
		run := &runDoc{RunID: id, CreatedAt: now(), CallerOperationID: caller, State: state,
			Parent: seam.ConversationCoordinate{ConversationID: chat, StandingAgentID: "agent"},
			Tasks:  []*taskDoc{{ID: id + "-task", Key: "task", State: state}}}
		if err := s.insert(run); err != nil {
			t.Fatal(err)
		}
	}
	add("started-while-paused", "chat", "turn", "running")
	add("other-chat", "elsewhere", "turn", "running")
	add("held", "chat", "turn", "held")
	add("started-by-the-operator", "chat", "", "running")
	runs, err := s.ReadGoalDAGRuns(context.Background(), seam.GoalDAGRunQuery{GoalID: "goal", StandingAgentID: "agent",
		TargetConversationIDs: []seam.OpaqueID{"chat"}})
	if err != nil || len(runs) != 1 || runs[0].RunID != "started-while-paused" {
		t.Fatalf("the goal waits for %+v (%v), want only started-while-paused", runs, err)
	}
}
