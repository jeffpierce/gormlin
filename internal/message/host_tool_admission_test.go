package message

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/seam"
	"io"
	"log/slog"
	"testing"
)

// The cancellation flag must fence new calls independently of delivery of the
// context cancellation signal. Already admitted calls retain in-flight semantics.
func TestHostToolAdmissionFencedByInflightCancel(t *testing.T) {
	op := &opState{dispatchStarted: true, cancelFunc: func() {}}
	a := &Authority{log: slog.New(slog.NewTextHandler(io.Discard, nil)), inFlight: map[seam.OpaqueID]*opState{"operation": op}}
	admit := a.hostToolAdmission(op)
	ctx := context.Background()
	if !admit(ctx) {
		t.Fatal("positive control was not admitted")
	}
	result, err := a.Cancel(ctx, "operation")
	if err != nil || result != seam.CancelEffectUnobserved {
		t.Fatalf("cancel outcome: %v %v", result, err)
	}
	if ctx.Err() != nil {
		t.Fatal("test must keep the request context live")
	}
	if admit(ctx) {
		t.Fatal("host call admitted after authoritative cancellation")
	}
}
