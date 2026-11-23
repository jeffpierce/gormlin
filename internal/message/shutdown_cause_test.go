package message

import (
	"io"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Only a cancellation the host's shutdown caused (the authority's mark, which an
// explicit Cancel clears) gets the host_shutdown cause; an operator cancel and
// every other outcome keep the cause they had.
func TestHostShutdownCause(t *testing.T) {
	a := &Authority{}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	exec := &seam.UnderlyingCause{Source: "internal/message", Type: "execution_cancelled"}
	if got := a.hostShutdownCause(&opState{shutdownCancellation: true}, seam.OutcomeCancelled, exec, log); got == nil || got.Type != seam.HostShutdownCauseType {
		t.Fatalf("shutdown cancel: %+v", got)
	}
	if got := a.hostShutdownCause(&opState{shutdownCancellation: true}, seam.OutcomeCancelled, nil, log); got == nil || got.Type != seam.HostShutdownCauseType {
		t.Fatalf("shutdown cancel with no cause: %+v", got)
	}
	if got := a.hostShutdownCause(&opState{}, seam.OutcomeCancelled, exec, log); got != exec {
		t.Fatalf("not a shutdown cancel: %+v", got)
	}
	operator := &seam.UnderlyingCause{Type: "operation_cancelled"}
	if got := a.hostShutdownCause(&opState{shutdownCancellation: true}, seam.OutcomeCancelled, operator, log); got != operator {
		t.Fatalf("operator cause overwritten: %+v", got)
	}
	if got := a.hostShutdownCause(&opState{shutdownCancellation: true}, seam.OutcomeFailed, exec, log); got != exec {
		t.Fatalf("failed outcome rewritten: %+v", got)
	}
}
