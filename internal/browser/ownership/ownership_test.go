package ownership_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/ownership"
	_ "github.com/jeffpierce/gormlin/internal/config"
	_ "github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
	_ "github.com/jeffpierce/gormlin/internal/usage"
)

func authorityFixture(t *testing.T, native func(context.Context, string) error) (*ownership.Authority, *ledger.Ledger, seam.SurfaceEndpoint, seam.BrowserActor) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	l, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "ownership.db"), log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	t.Cleanup(cancel)
	if _, _, err = l.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	endpoint := seam.SurfaceEndpoint{EndpointID: "endpoint", Generation: 1, PrincipalID: "principal", HostID: "host"}
	a, err := ownership.New(ctx, ownership.NewStore(l), "target", 1, endpoint, native, nil, log)
	if err != nil {
		t.Fatal(err)
	}
	actor := seam.BrowserActor{OperationID: "operation", ConversationID: "conversation", StandingAgentID: "agent", PrincipalID: endpoint.PrincipalID, HostID: endpoint.HostID, EndpointID: endpoint.EndpointID, EndpointGeneration: 1, AttachmentID: "attachment", AttachmentRevision: 1, AcceptedAt: time.Now().UTC()}
	return a, l, endpoint, actor
}
func awaitSignal(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(3 * time.Second):
		t.Fatal("bounded handoff did not signal")
	}
}
func awaitError(t *testing.T, ch <-chan error) error {
	t.Helper()
	select {
	case err := <-ch:
		return err
	case <-time.After(3 * time.Second):
		t.Fatal("bounded handoff did not settle")
		return nil
	}
}
func receiptCount(t *testing.T, l *ledger.Ledger, cause string) int {
	t.Helper()
	tx, err := l.BeginRead(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Close()
	var n int
	if err = tx.QueryRow(context.Background(), `SELECT COUNT(*) FROM browser_ownership_receipts WHERE cause=?`, cause).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// The production authority and journal run here; only native completion is
// deliberately held. A takeover must fence it before waiting for restoration.
func TestPriorityTakeoverRevokesPendingAcquisition(t *testing.T) {
	entered, restoreRelease, validated := make(chan struct{}), make(chan struct{}), make(chan struct{})
	a, l, endpoint, actor := authorityFixture(t, func(ctx context.Context, label string) error {
		if label != "" {
			close(entered)
			<-ctx.Done()
			return ctx.Err()
		}
		select {
		case <-restoreRelease:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	lifetime := make(chan struct{})
	acquired := make(chan error, 1)
	go func() { _, err := a.Acquire(context.Background(), actor, lifetime); acquired <- err }()
	awaitSignal(t, entered)
	pending := a.Snapshot()
	result := make(chan error, 1)
	go func() {
		result <- a.Control("take_wheel", 0, "old displayed operation", endpoint, func(operation seam.OpaqueID) {
			if operation != actor.OperationID {
				t.Errorf("takeover resolved %q", operation)
			}
			close(validated)
		})
	}()
	awaitSignal(t, validated)
	fenced := a.Snapshot()
	if fenced.State != "transition" || fenced.AutoAcquire || fenced.Revision <= pending.Revision {
		t.Fatalf("priority fence missing: %+v", fenced)
	}
	if err := awaitError(t, acquired); err == nil {
		t.Fatal("revoked acquisition succeeded")
	}
	close(restoreRelease)
	if err := awaitError(t, result); err != nil {
		t.Fatal(err)
	}
	final := a.Snapshot()
	if final.State != "human" || final.Owner != nil || final.AutoAcquire {
		t.Fatalf("wrong final owner: %+v", final)
	}
	if receiptCount(t, l, "acquired") != 0 || receiptCount(t, l, "take_wheel") != 1 {
		t.Fatal("revoked epoch published a successful acquisition or lost takeover receipt")
	}
	auto, _, err := ownership.NewStore(l).Settings(context.Background())
	if err != nil || auto {
		t.Fatalf("manual latch not durable: %t %v", auto, err)
	}
	var stoppedOperation seam.OpaqueID
	err = a.Control("stop_agent", pending.Revision, "old displayed operation", endpoint, func(operation seam.OpaqueID) {
		stoppedOperation = operation
		close(lifetime)
	})
	if err != nil || stoppedOperation != actor.OperationID {
		t.Fatalf("Stop did not resolve the still-live displaced operation: %q %v", stoppedOperation, err)
	}
}

func TestValidatedStopFailureHasDurableReceipt(t *testing.T) {
	nativeFailure := errors.New("native restore failed")
	a, l, endpoint, actor := authorityFixture(t, func(_ context.Context, label string) error {
		if label == "" {
			return nativeFailure
		}
		return nil
	})
	lifetime := make(chan struct{})
	guard, err := a.Acquire(context.Background(), actor, lifetime)
	if err != nil {
		t.Fatal(err)
	}
	owner := a.Snapshot()
	callback := false
	err = a.Control("stop_agent", owner.Revision, actor.OperationID, endpoint, func(operation seam.OpaqueID) { callback = operation == actor.OperationID })
	var ce *ownership.ControlError
	if !errors.As(err, &ce) || !ce.Validated || !callback || !errors.Is(err, nativeFailure) {
		t.Fatalf("validated failure lost identity/cause: %#v", err)
	}
	if guard() == nil {
		t.Fatal("old guard survived failed restoration")
	}
	if a.Snapshot().State != "unavailable" || receiptCount(t, l, "native_or_receipt_failure") != 1 {
		t.Fatal("native failure missing retained unavailable receipt")
	}
}

// Stop closes the message lifetime at the priority CAS callback. Keep that
// callback open across watcher ticks: serial is still free in this exact live
// failure window, so merely blocking inside native restoration would miss it.
func TestStopLifetimeEndDoesNotRevokeRestoration(t *testing.T) {
	validated, callbackRelease := make(chan struct{}), make(chan struct{})
	restoreEntered, restoreRelease := make(chan struct{}), make(chan struct{})
	a, l, endpoint, actor := authorityFixture(t, func(ctx context.Context, label string) error {
		if label != "" {
			return nil
		}
		close(restoreEntered)
		select {
		case <-restoreRelease:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	var releaseCallback, releaseRestore sync.Once
	t.Cleanup(func() {
		releaseCallback.Do(func() { close(callbackRelease) })
		releaseRestore.Do(func() { close(restoreRelease) })
	})
	lifetime := make(chan struct{})
	guard, err := a.Acquire(context.Background(), actor, lifetime)
	if err != nil {
		t.Fatal(err)
	}
	owner := a.Snapshot()
	stopped := make(chan error, 1)
	go func() {
		stopped <- a.Control("stop_agent", owner.Revision, actor.OperationID, endpoint, func(_ seam.OpaqueID) {
			close(lifetime)
			close(validated)
			<-callbackRelease
		})
	}()
	awaitSignal(t, validated)
	transition := a.Snapshot()
	if transition.State != "transition" || transition.Revision != owner.Revision+1 {
		t.Fatalf("Stop did not establish transition: %+v", transition)
	}
	if guard() == nil {
		t.Fatal("Stop did not immediately revoke input")
	}
	<-time.After(800 * time.Millisecond) // More than three production watcher ticks.
	observed := a.Snapshot()
	if observed.State != "transition" || observed.Revision != transition.Revision {
		t.Fatalf("watcher revoked in-flight Stop epoch: %+v", observed)
	}
	if receiptCount(t, l, "resume_operation_ended") != 0 {
		t.Fatal("handback expiry was journaled before human restoration")
	}
	releaseCallback.Do(func() { close(callbackRelease) })
	awaitSignal(t, restoreEntered)
	<-time.After(350 * time.Millisecond)
	observed = a.Snapshot()
	if observed.State != "transition" || observed.Revision != transition.Revision {
		t.Fatalf("restoration epoch changed while native gate pending: %+v", observed)
	}
	releaseRestore.Do(func() { close(restoreRelease) })
	if err = awaitError(t, stopped); err != nil {
		t.Fatal(err)
	}
	final := a.Snapshot()
	if final.State != "human" || final.Owner != nil || final.AutoAcquire {
		t.Fatalf("Stop did not settle human ownership: %+v", final)
	}
	if receiptCount(t, l, "stop_agent") != 1 {
		t.Fatal("Stop completion receipt missing")
	}
}
