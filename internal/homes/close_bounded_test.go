package homes

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

func TestCloseWithinSharesWorkerAndRequiresObservedCompletion(t *testing.T) {
	h, err := Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	finish, err := h.Jobs.BeginOwnerOperation(context.Background(), "job")
	if err != nil {
		t.Fatal(err)
	}
	defer finish()
	longCtx, cancelLong := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancelLong()
	done := make(chan error, 1)
	go func() { done <- h.CloseWithin(longCtx) }()
	var attempt *closeAttempt
	deadline := time.After(time.Second)
	for attempt == nil {
		h.closeMu.Lock()
		attempt = h.closeAttempt
		h.closeMu.Unlock()
		if attempt != nil {
			break
		}
		select {
		case <-deadline:
			t.Fatal("close worker did not start")
		default:
			time.Sleep(time.Millisecond)
		}
	}
	shortCtx, cancelShort := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancelShort()
	if err = h.CloseWithin(shortCtx); !errors.Is(err, jobfiles.ErrStoreBusy) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("bounded close: %v", err)
	}
	h.closeMu.Lock()
	same := h.closeAttempt == attempt
	h.closeMu.Unlock()
	if !same {
		t.Fatal("second close started another worker")
	}
	if h.ProfileReleaseAllowed() {
		t.Fatal("timed-out close released profile")
	}
	finish()
	if err = <-done; err != nil {
		t.Fatalf("shared worker did not finish: %v", err)
	}
	if !h.ProfileReleaseAllowed() {
		t.Fatal("observed successful close did not release profile hold")
	}
}

func TestCloseWithinTimeoutKeepsLateCompletionHeld(t *testing.T) {
	h, err := Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	finish, err := h.Jobs.BeginOwnerOperation(context.Background(), "job")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancel()
	if err = h.CloseWithin(ctx); !errors.Is(err, jobfiles.ErrStoreBusy) {
		t.Fatalf("expected busy close: %v", err)
	}
	finish()
	// A later explicit call owns the acknowledgment even if the old worker
	// completed just after the first caller timed out.
	if h.ProfileReleaseAllowed() {
		t.Fatal("timeout released profile without observation")
	}
	retry, stop := context.WithTimeout(context.Background(), 2*time.Second)
	defer stop()
	for {
		err = h.CloseWithin(retry)
		if err == nil {
			break
		}
		if !errors.Is(err, jobfiles.ErrStoreBusy) || retry.Err() != nil {
			t.Fatalf("retry close: %v", err)
		}
		time.Sleep(time.Millisecond)
	}
	if !h.ProfileReleaseAllowed() {
		t.Fatal("explicit successful retry did not release profile hold")
	}
}
