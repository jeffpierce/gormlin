package conversation

import (
	"context"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A saved acceptance is replayed only for the exact frozen command. A saved
// decision (refusal or hold) answers any later command with its command id:
// the retry is not compared with the command that was decided.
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
			if kind == "decision" {
				if err != nil || replay == nil || replay.OperationID != accepted.OperationID {
					t.Fatalf("changed command did not get the saved decision: %+v %v", replay, err)
				}
				if _, claim, err = other.ReserveWorkCommand(ctx); claim != nil || !errors.As(err, &ready) {
					t.Fatalf("changed command with a saved decision did not require replay: %v", err)
				}
				return
			}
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
