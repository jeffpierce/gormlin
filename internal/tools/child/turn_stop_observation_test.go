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
