package jobcontrol

import (
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A stopped container's completion can never be confirmed afterwards, so it no longer holds
// the job open: the hold is dropped, the unknown is carried into the settlement, and another
// close failure is still held.
func TestUnconfirmedContainerCompletionNoLongerHoldsTheJob(t *testing.T) {
	a := &Authority{Options: Options{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}}
	unknown := errors.Join(errors.New("stop requested"), seam.ErrJobProcessExternalOutcomeUnknown)
	held := func(process *scriptedProcess, closeErr error) *execution {
		e := &execution{process: process, cleanupCloseErr: closeErr}
		e.externalUnconfirmed.Store(true)
		e.closeFailed.Store(true)
		e.cleanupUnobservable.Store(true)
		return e
	}

	e := held(&scriptedProcess{closed: unknown}, unknown)
	a.acceptExternalUnknown(e)
	if e.externalUnconfirmed.Load() || e.closeFailed.Load() || e.cleanupUnobservable.Load() || e.cleanupCloseErr != nil {
		t.Fatalf("hold kept: external=%v closeFailed=%v unobservable=%v err=%v", e.externalUnconfirmed.Load(), e.closeFailed.Load(), e.cleanupUnobservable.Load(), e.cleanupCloseErr)
	}
	if e.pendingSettlement == nil || !e.pendingSettlement.ExternalOutcomeUnconfirmed {
		t.Fatal("the unknown was not carried into the settlement")
	}

	reader := errors.Join(unknown, seam.ErrJobProcessReaderCloseUnconfirmed)
	e = held(&scriptedProcess{closed: unknown}, reader)
	a.acceptExternalUnknown(e)
	if !e.externalUnconfirmed.Load() || !e.closeFailed.Load() {
		t.Fatal("an unresolved reader close was released along with the container")
	}

	e = held(&scriptedProcess{closed: errors.New("handle busy")}, unknown)
	a.acceptExternalUnknown(e)
	if !e.externalUnconfirmed.Load() || !e.closeFailed.Load() {
		t.Fatal("a different failure on the stop check was released")
	}
}
