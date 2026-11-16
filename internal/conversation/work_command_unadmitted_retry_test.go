package conversation

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// sendWorkAttempt makes the calls the message authority makes for one work
// send up to the conversation's own boundaries: reserve the command, bind the
// operation, and mark it before route selection.
func sendWorkAttempt(t *testing.T, dispatch *WorkDispatch, operation seam.OpaqueID) (context.Context, seam.MessageCommandReservation) {
	t.Helper()
	ctx, reservation, err := dispatch.ReserveWorkCommand(context.Background())
	if err != nil {
		t.Fatalf("reserve work command: %v", err)
	}
	if err = reservation.BindOperation(operation); err != nil {
		t.Fatalf("bind operation: %v", err)
	}
	if err = reservation.MarkPossibleEffect(operation); err != nil {
		t.Fatalf("mark before route selection: %v", err)
	}
	return ctx, reservation
}

func forgetCommand(t *testing.T, id seam.OpaqueID, operations ...seam.OpaqueID) {
	t.Cleanup(func() {
		pendingCommands.Lock()
		delete(pendingCommands.entries, id)
		pendingCommands.Unlock()
		journal.mu.Lock()
		for _, op := range operations {
			delete(journal.intents, string(op))
		}
		journal.mu.Unlock()
	})
}

func requireJournalCause(t *testing.T, err error, cause string) {
	t.Helper()
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.UnderlyingCause.Type != cause {
		t.Fatalf("expected %s, got %v", cause, err)
	}
}

// A send refused before its turn was admitted, whose refusal could not be
// recorded either, leaves nothing behind: the retry of the same command is
// judged afresh and admitted.
func TestWorkCommandRefusedBeforeAdmissionIsRetriedAndAdmitted(t *testing.T) {
	_, producer, dispatch, command, accepted := workStopFixture(t)
	retry := accepted
	retry.OperationID = seam.NewOpaqueID()
	forgetCommand(t, dispatch.command.CommandID, retry.OperationID)
	var refusing atomic.Bool
	refusing.Store(true)
	producer.validator = func(context.Context, seam.WorkProducerIdentity, int64) error {
		if refusing.Load() {
			return errors.New("synthetic producer refusal")
		}
		return nil
	}

	ctx, reservation := sendWorkAttempt(t, dispatch, accepted.OperationID)
	if _, err := dispatch.BeginWorkDispatch(ctx, command, accepted); err == nil {
		t.Fatal("refused dispatch was admitted")
	}
	rejected := accepted
	rejected.State = seam.AcceptanceRejected
	rejected.Error = &seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "synthetic refusal"}
	if decision, _, err := dispatch.RecordWorkDecision(ctx, command, rejected, seam.OutcomeFailed); err == nil || decision != nil {
		t.Fatalf("refusal was recorded: %+v %v", decision, err)
	}
	reservation.Finish(false)

	refusing.Store(false)
	if _, replay, err := dispatch.Prepare(context.Background()); err != nil || replay != nil {
		t.Fatalf("retry of an unadmitted command was not judged afresh: %+v %v", replay, err)
	}
	ctx, reservation = sendWorkAttempt(t, dispatch, retry.OperationID)
	if _, err := dispatch.BeginWorkDispatch(ctx, command, retry); err != nil {
		t.Fatalf("retry was not admitted: %v", err)
	}
	reservation.Finish(true)
	if _, replay, err := dispatch.Prepare(context.Background()); err != nil || replay == nil || replay.OperationID != retry.OperationID {
		t.Fatalf("retry's admission is not the retained one: %+v %v", replay, err)
	}
}

// A send whose admission was entered and then failed may have taken effect:
// its command stays refused until reconciled, and the refusal is logged once
// and then at most once per interval with the running count.
func TestWorkCommandEnteredAdmissionStaysUncertain(t *testing.T) {
	_, _, dispatch, command, accepted := workStopFixture(t)
	forgetCommand(t, dispatch.command.CommandID)
	ctx, reservation := sendWorkAttempt(t, dispatch, accepted.OperationID)
	barrier := &appendBarrier{Context: ctx, entered: make(chan struct{}), release: make(chan struct{}), failure: errors.New("synthetic append failure")}
	close(barrier.release)
	var unsettled *seam.WorkAdmissionUnsettledError
	if _, err := dispatch.BeginWorkDispatch(barrier, command, accepted); !errors.As(err, &unsettled) {
		t.Fatalf("entered admission did not stay unsettled: %v", err)
	}
	reservation.Finish(false)
	if _, replay, err := dispatch.Prepare(context.Background()); replay != nil || !errors.As(err, &unsettled) || unsettled.OperationID != accepted.OperationID {
		t.Fatalf("retry was not held for the original operation: %+v %v", replay, err)
	}

	var logged bytes.Buffer
	prior := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(prior) })
	for range 2 {
		_, again, err := dispatch.ReserveWorkCommand(context.Background())
		if again != nil {
			t.Fatal("an uncertain command was reserved again")
		}
		requireJournalCause(t, err, "command_effect_uncertain")
	}
	if lines := strings.Count(logged.String(), "conversation.command.refused"); lines != 1 {
		t.Fatalf("two refusals within the interval logged %d lines:\n%s", lines, logged.String())
	}
	pendingCommands.Lock()
	claim := pendingCommands.entries[dispatch.command.CommandID]
	claim.refusals.logged = claim.refusals.logged.Add(-commandRefusalLogInterval - time.Second)
	pendingCommands.Unlock()
	_, _, err := dispatch.ReserveWorkCommand(context.Background())
	requireJournalCause(t, err, "command_effect_uncertain")
	out := logged.String()
	if strings.Count(out, "conversation.command.refused") != 2 || !strings.Contains(out, "level=WARN") ||
		!strings.Contains(out, "refusals=3") || !strings.Contains(out, "command_id="+string(dispatch.command.CommandID)) {
		t.Fatalf("refusal log after the interval:\n%s", out)
	}
}
