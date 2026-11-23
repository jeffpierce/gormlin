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

// A send whose admission was entered and then failed is settled at once: the
// failed admission leaves no intent and no kept claim, so the same command id,
// sent again, is admitted as new. A resend of a command that WAS admitted is the
// refusal that stays (see TestWorkCommandResendAfterAdmissionIsRefusedAsSent).
func TestWorkCommandEnteredAdmissionIsReleasedAfterFailure(t *testing.T) {
	_, _, dispatch, command, accepted := workStopFixture(t)
	forgetCommand(t, dispatch.command.CommandID, accepted.OperationID)
	ctx, reservation := sendWorkAttempt(t, dispatch, accepted.OperationID)
	barrier := &appendBarrier{Context: ctx, entered: make(chan struct{}), release: make(chan struct{}), failure: errors.New("synthetic append failure")}
	close(barrier.release)
	var unsettled *seam.WorkAdmissionUnsettledError
	if _, err := dispatch.BeginWorkDispatch(barrier, command, accepted); err == nil || errors.As(err, &unsettled) {
		t.Fatalf("entered admission did not fail with its ordinary cause: %v", err)
	}
	reservation.Finish(false)
	pendingCommands.Lock()
	_, kept := pendingCommands.entries[dispatch.command.CommandID]
	pendingCommands.Unlock()
	if kept {
		t.Fatal("a failed command kept its claim")
	}
	if _, replay, err := dispatch.Prepare(context.Background()); err != nil || replay != nil {
		t.Fatalf("retry was not judged afresh: %+v %v", replay, err)
	}
	retry := accepted
	retry.OperationID = seam.NewOpaqueID()
	forgetCommand(t, dispatch.command.CommandID, retry.OperationID)
	ctx, reservation = sendWorkAttempt(t, dispatch, retry.OperationID)
	if _, err := dispatch.BeginWorkDispatch(ctx, command, retry); err != nil {
		t.Fatalf("retry was not admitted: %v", err)
	}
	reservation.Finish(true)
}

// The same command id sent again after its dispatch was admitted is refused with
// a plain "already sent" cause, whether or not the first attempt ended cleanly.
// This is the duplicate-paid-request guard.
func TestWorkCommandResendAfterAdmissionIsRefusedAsSent(t *testing.T) {
	_, _, dispatch, command, accepted := workStopFixture(t)
	forgetCommand(t, dispatch.command.CommandID, accepted.OperationID)
	ctx, reservation := sendWorkAttempt(t, dispatch, accepted.OperationID)
	if _, err := dispatch.BeginWorkDispatch(ctx, command, accepted); err != nil {
		t.Fatalf("admission: %v", err)
	}
	reservation.Finish(false)
	var logged bytes.Buffer
	prior := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelInfo})))
	t.Cleanup(func() { slog.SetDefault(prior) })
	for range 2 {
		_, again, err := dispatch.ReserveWorkCommand(context.Background())
		if again != nil || err == nil {
			t.Fatalf("a resend after admission was reserved again: %v", err)
		}
		if strings.Contains(err.Error(), "reconcile") {
			t.Fatalf("refusal still talks about reconciling: %v", err)
		}
	}
}

// At the registry bound the oldest kept claim is evicted and logged; a full
// table never refuses a new command.
func TestCommandRegistryFullEvictsOldestKeptClaim(t *testing.T) {
	var logged bytes.Buffer
	prior := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(prior) })
	ids := make([]seam.OpaqueID, 0, maxPendingCommands)
	pendingCommands.Lock()
	saved := pendingCommands.entries
	pendingCommands.entries = make(map[seam.OpaqueID]*commandClaim, maxPendingCommands)
	base := time.Now().Add(-time.Hour)
	for i := 0; i < maxPendingCommands; i++ {
		id := seam.OpaqueID(seam.NewOpaqueID())
		ids = append(ids, id)
		pendingCommands.entries[id] = &commandClaim{id: id, kind: commandOwnerDispatch, uncertain: true, created: base.Add(time.Duration(i) * time.Second)}
	}
	pendingCommands.Unlock()
	t.Cleanup(func() { pendingCommands.Lock(); pendingCommands.entries = saved; pendingCommands.Unlock() })
	claim, err := reserveOwnedCommand(commandOwnerDispatch, seam.NewOpaqueID(), struct{ N int }{1})
	if err != nil || claim == nil {
		t.Fatalf("a full registry refused a new command: %v", err)
	}
	pendingCommands.Lock()
	_, oldestKept := pendingCommands.entries[ids[0]]
	size := len(pendingCommands.entries)
	pendingCommands.Unlock()
	if oldestKept || size != maxPendingCommands {
		t.Fatalf("oldest kept claim not evicted: oldestKept=%v size=%d", oldestKept, size)
	}
	if !strings.Contains(logged.String(), "conversation.command.claim_evicted") || !strings.Contains(logged.String(), "level=WARN") {
		t.Fatalf("eviction not logged:\n%s", logged.String())
	}
	claim.finish(true)
}
