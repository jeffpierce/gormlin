package message

import (
	"context"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/statewatch"
)

// waitingInputs is a store whose conversation has one item waiting.
type waitingInputs struct {
	seam.MessageStore
	seam.InboxScopedTurnStore
	item seam.InboxItem
}

func (s *waitingInputs) PersonWaits(_ context.Context, _, _ seam.OpaqueID, scope seam.InboxScope) bool {
	return scope.Takes(s.item)
}

type fixedGoalHold struct {
	seam.GoalExecutionSnapshotAuthority
	held bool
	err  error
}

func (g fixedGoalHold) HoldGoalChildConversation(context.Context, seam.OpaqueID) (seam.OpaqueID, seam.GoalState, bool, error) {
	return "goal", seam.GoalPaused, g.held, g.err
}

func (fixedGoalHold) SubscribeGoalWrites() *statewatch.Signal { return statewatch.NewSignal() }

// A command moves to the background only for input its turn will be given. A
// steer a goal holds moves none, however many commands the turn starts; what the
// person typed moves them whatever the goal says.
func TestCommandsMoveOnlyForInputTheTurnTakes(t *testing.T) {
	typed, steer := seam.InboxItem{Origin: seam.InboxOriginOperator}, seam.InboxItem{Origin: seam.InboxOriginAgent}
	for name, c := range map[string]struct {
		item  seam.InboxItem
		goal  fixedGoalHold
		waits bool
	}{
		"steer, goal active":     {item: steer, waits: true},
		"steer, goal held":       {item: steer, goal: fixedGoalHold{held: true}},
		"steer, goal unreadable": {item: steer, goal: fixedGoalHold{err: errors.New("goal file is busy")}},
		"typed, goal held":       {item: typed, goal: fixedGoalHold{held: true}, waits: true},
	} {
		t.Run(name, func(t *testing.T) {
			a, _, _ := steerFixture(true)
			a.inFlight["op"].conversationID = "worker"
			a.inFlight["op"].binding.ExecutionMode = seam.ExecutionModeOrdinary
			a.store, a.goalExecutions = &waitingInputs{item: c.item}, c.goal
			if got := a.InputWaits("op"); got != c.waits {
				t.Fatalf("input waits = %v", got)
			}
		})
	}
}

// Whether a steer cuts a turn that waits on a command it could move, or sits
// between two calls, depends on whether that turn's next boundary takes the text.
func TestAHeldSteerCutsWhereTheBoundaryWouldNotTakeIt(t *testing.T) {
	for name, waiting := range map[string]int{"waits on a command": 1, "between two calls": 0} {
		for _, held := range []bool{false, true} {
			a, store, _ := steerFixture(true)
			store.op.hostCalls = waiting
			a.live = &liveControlOwner{invocations: map[seam.OpaqueID]*liveInvocation{"op": {ordinary: true, host: &ordinaryControlState{phase: "host_tool_round"}}}}
			if got := a.steerCuts("op", true, waiting, held); got != held {
				t.Errorf("%s, held %v: cuts = %v", name, held, got)
			}
		}
	}
}
