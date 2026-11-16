package child

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestTurnChildStopUsesExactOperationAndKeepsNotFoundUnconfirmed(t *testing.T) {
	var log bytes.Buffer
	authority := message.New(message.Config{Logger: slog.New(slog.NewTextHandler(&log, nil))})
	t.Cleanup(authority.Close)
	origin, operation := seam.OpaqueID("child-origin"), seam.OpaqueID("latest-operation")
	stop := seam.WorkerRosterStopReply{Disposition: "cancel_requested",
		Invocation: &seam.WorkInvocation{WorkOriginID: origin, Sequence: 2, Accepted: seam.Accepted{Envelope: seam.Envelope{OperationID: operation}}},
		WorkStop:   &seam.WorkOperatorStopReceipt{StopID: "stop", CommandID: "stop-command", WorkOriginID: origin, InvocationSequence: 2, LatestOperationID: operation}}
	disposition, err := observeTurnChildStop(context.Background(), Config{Messages: authority}, origin, stop, message.CancellationCauseParentTurnStop)
	if err == nil || disposition != "" || !strings.Contains(err.Error(), "not confirmed") {
		t.Fatalf("unavailable operation reported as confirmed: %q, %v", disposition, err)
	}
	if !strings.Contains(log.String(), "target_operation_id=latest-operation") {
		t.Fatalf("message authority did not receive exact latest operation: %s", log.String())
	}
}

func TestTurnChildStopRejectsUnqualifiedAndTerminalWithoutEvidence(t *testing.T) {
	origin := seam.OpaqueID("child-origin")
	for name, reply := range map[string]seam.WorkerRosterStopReply{
		"missing stop":      {Disposition: "stopped"},
		"unobserved finish": {Disposition: "already_finished", Invocation: &seam.WorkInvocation{WorkOriginID: origin}},
		"wrong operation": {Disposition: "cancel_requested", Invocation: &seam.WorkInvocation{WorkOriginID: origin, Sequence: 2,
			Accepted: seam.Accepted{Envelope: seam.Envelope{OperationID: "new"}}},
			WorkStop: &seam.WorkOperatorStopReceipt{StopID: "stop", CommandID: "stop-command", WorkOriginID: origin, InvocationSequence: 2, LatestOperationID: "old"}},
	} {
		t.Run(name, func(t *testing.T) {
			if got, err := observeTurnChildStop(context.Background(), Config{}, origin, reply, message.CancellationCauseParentTurnStop); err == nil || got != "" {
				t.Fatalf("unqualified stop was accepted: %q, %v", got, err)
			}
		})
	}
	finished := seam.WorkerRosterStopReply{Disposition: "already_finished", Invocation: &seam.WorkInvocation{WorkOriginID: origin,
		Accepted: seam.Accepted{Envelope: seam.Envelope{OperationID: "done"}}, Result: &seam.Result{Envelope: seam.Envelope{OperationID: "done"}, Outcome: seam.OutcomeCompleted}}}
	if got, err := observeTurnChildStop(context.Background(), Config{}, origin, finished, message.CancellationCauseParentTurnStop); err != nil || got != message.ChildStopAlreadyTerminal {
		t.Fatalf("observed finish not recognized: %q, %v", got, err)
	}
}

// A stopped turn's closing line counts a subagent as finished only from saved
// evidence the stop path also treats as finished.
func TestChildWorkFinishedReadsSavedState(t *testing.T) {
	target := seam.ConversationCoordinate{ConversationID: "child-conversation"}
	terminal := &seam.WorkInvocation{Command: seam.WorkDispatchCommand{Target: target},
		Accepted: seam.Accepted{Envelope: seam.Envelope{OperationID: "op"}}, Result: &seam.Result{Envelope: seam.Envelope{OperationID: "op"}, Outcome: seam.OutcomeCompleted}}
	running := &seam.WorkInvocation{Command: seam.WorkDispatchCommand{Target: target}, Accepted: seam.Accepted{Envelope: seam.Envelope{OperationID: "op"}}}
	for name, tc := range map[string]struct {
		snapshot seam.WorkExecutionSnapshot
		finished bool
	}{
		"queued":                 {seam.WorkExecutionSnapshot{}, false},
		"running":                {seam.WorkExecutionSnapshot{Invocation: running, CurrentTarget: target}, false},
		"terminal":               {seam.WorkExecutionSnapshot{Invocation: terminal, CurrentTarget: target}, true},
		"rollover pending":       {seam.WorkExecutionSnapshot{Invocation: terminal, CurrentTarget: target, RolloverPending: true}, false},
		"continues in successor": {seam.WorkExecutionSnapshot{Invocation: terminal, RolloverCommandID: "r", CurrentTarget: seam.ConversationCoordinate{ConversationID: "successor"}}, false},
		"stopped before start":   {seam.WorkExecutionSnapshot{Stop: &seam.ChildStopReceipt{}}, true},
		"admission refused":      {seam.WorkExecutionSnapshot{Decision: &seam.WorkAdmissionDecision{}}, true},
	} {
		if got := childWorkFinished(tc.snapshot); got != tc.finished {
			t.Errorf("%s: finished=%v, want %v", name, got, tc.finished)
		}
	}
}
