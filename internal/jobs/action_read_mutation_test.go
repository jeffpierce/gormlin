package jobs

import (
	"context"
	"io"
	"log/slog"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type recoveredActionHandler struct {
	slog.Handler
	store   *Store
	target  seam.JobTarget
	command seam.OpaqueID
	once    atomic.Bool
	result  chan error
}

type panicRecoveryHandler struct{ slog.Handler }

func (h panicRecoveryHandler) Handle(_ context.Context, r slog.Record) error {
	if r.Message == "job action lookup recovered" {
		panic("synthetic logger failure")
	}
	return nil
}

func TestActionRecoveryLoggerPanicReleasesOwner(t *testing.T) {
	_, store, job := actionFixture(t)
	ctx := context.Background()
	command := seam.JobCancelCommand{JobTarget: job.JobTarget, CommandID: "panic-read", ExpectedRevision: 1}
	if _, err := store.AdmitCancel(ctx, command); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AdmitCancel(ctx, seam.JobCancelCommand{JobTarget: job.JobTarget, CommandID: "newer", ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	if err := store.withActions(job.JobTarget, func(dir string) error { return os.Remove(actionIndexPath(dir, command.CommandID)) }); err != nil {
		t.Fatal(err)
	}
	store.log = slog.New(panicRecoveryHandler{Handler: slog.NewTextHandler(io.Discard, nil)})
	panicked := false
	func() {
		defer func() { panicked = recover() != nil }()
		_, _, _ = store.FindAction(ctx, job.JobTarget, command.CommandID)
	}()
	if !panicked {
		t.Fatal("fixture did not exercise logger panic")
	}
	store.log = slog.New(slog.NewTextHandler(io.Discard, nil))
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if _, found, err := store.FindAction(ctx, job.JobTarget, command.CommandID); err != nil || !found {
		t.Fatalf("owner held after panic: found=%v err=%v", found, err)
	}
}

func (h *recoveredActionHandler) Handle(ctx context.Context, record slog.Record) error {
	if record.Message != "job action lookup recovered" || !h.once.CompareAndSwap(false, true) {
		return nil
	}
	retry, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	_, found, err := h.store.FindAction(retry, h.target, h.command)
	if err == nil && !found {
		err = jobErr(seam.CodeJobMissing, "recovered action was not found")
	}
	h.result <- err
	return nil
}

func TestActionReadRecoveryLoggerCanReenter(t *testing.T) {
	_, store, job := actionFixture(t)
	ctx := context.Background()
	command := seam.JobCancelCommand{JobTarget: job.JobTarget, CommandID: "recover-read", ExpectedRevision: 1}
	if _, err := store.AdmitCancel(ctx, command); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AdmitCancel(ctx, seam.JobCancelCommand{JobTarget: job.JobTarget, CommandID: "newer", ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	if err := store.withActions(job.JobTarget, func(dir string) error { return os.Remove(actionIndexPath(dir, command.CommandID)) }); err != nil {
		t.Fatal(err)
	}
	handler := &recoveredActionHandler{Handler: slog.NewTextHandler(io.Discard, nil), store: store, target: job.JobTarget, command: command.CommandID, result: make(chan error, 1)}
	store.log = slog.New(handler)
	if _, found, err := store.FindAction(ctx, job.JobTarget, command.CommandID); err != nil || !found {
		t.Fatalf("recover action: found=%v err=%v", found, err)
	}
	select {
	case err := <-handler.result:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("reentrant action read did not finish")
	}
}

func TestActionReadErrorReleasesOwner(t *testing.T) {
	_, store, job := actionFixture(t)
	ctx := context.Background()
	if _, _, err := store.FindAction(ctx, seam.JobTarget{JobID: job.JobID, JobAttemptID: "wrong-attempt"}, "missing"); err == nil {
		t.Fatal("mismatched attempt was accepted")
	}
	if _, err := store.AdmitCancel(ctx, seam.JobCancelCommand{JobTarget: job.JobTarget, CommandID: "after-error", ExpectedRevision: 1}); err != nil {
		t.Fatalf("owner remained held after read error: %v", err)
	}
}
