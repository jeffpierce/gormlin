package conversation

import (
	"context"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A saved acceptance or refusal is replayed only for the original command.
func TestWorkReplayRequiresExactFrozenCommand(t *testing.T) {
	for _, kind := range []string{"invocation", "decision"} {
		t.Run(kind, func(t *testing.T) {
			s, producer, dispatch, command, accepted := workStopFixture(t)
			ctx := context.Background()
			if kind == "invocation" {
				if _, err := dispatch.BeginWorkDispatch(ctx, command, accepted); err != nil {
					t.Fatal(err)
				}
			} else {
				accepted.State = seam.AcceptanceRejected
				accepted.Error = &seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "synthetic refusal"}
				if decision, _, err := dispatch.RecordWorkDecision(ctx, command, accepted, seam.OutcomeFailed); err != nil || decision == nil {
					t.Fatalf("record decision: %+v %v", decision, err)
				}
			}
			_, replay, err := dispatch.Prepare(ctx)
			if err != nil || replay == nil || replay.OperationID != accepted.OperationID {
				t.Fatalf("exact command did not replay: %+v %v", replay, err)
			}
			_, claim, reserveErr := dispatch.ReserveWorkCommand(ctx)
			var ready *seam.WorkCommandReplayReadyError
			if claim != nil || !errors.As(reserveErr, &ready) {
				t.Fatalf("committed command did not require replay before routing: %v", reserveErr)
			}
			changed := dispatch.command
			changed.Stream = !changed.Stream
			other, err := s.NewWorkDispatch(producer, dispatch.owner, changed)
			if err != nil {
				t.Fatal(err)
			}
			_, replay, err = other.Prepare(ctx)
			var typed seam.TypedError
			if replay != nil || !errors.As(err, &typed) || typed.Code != seam.CodeConversationActionConflict {
				t.Fatalf("changed command was replayed: %+v %v", replay, err)
			}
			_, claim, err = other.ReserveWorkCommand(ctx)
			if claim != nil || !errors.As(err, &typed) || typed.Code != seam.CodeConversationActionConflict {
				t.Fatalf("changed command passed reservation: %v", err)
			}
		})
	}
}
