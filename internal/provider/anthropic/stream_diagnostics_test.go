package anthropic

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
)

func TestStreamDiagnosticsDoNotCountExpectedCancellationAsError(t *testing.T) {
	ring := diag.NewRing()
	log := slog.New(diag.NewRingHandler(ring))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	logStreamDecodeFailure(log, ctx, fmt.Errorf("decode stream: %w", context.Canceled), nil)
	_, _, _, errorsAfter, _ := ring.Snapshot(0, 10)
	if errorsAfter != 0 {
		t.Fatalf("expected cancellation increased diagnostic error count to %d", errorsAfter)
	}

	logStreamDecodeFailure(log, ctx, errors.Join(context.Canceled, errors.New("independent decode failure")), nil)
	_, _, _, errorsAfter, _ = ring.Snapshot(0, 10)
	if errorsAfter != 0 { // a broken stream is a provider-side WARN, not an ERROR
		t.Fatalf("joined independent failure error count = %d, want 0", errorsAfter)
	}

	logStreamDecodeFailure(log, ctx, errors.New("malformed stream frame"), nil)
	_, _, _, errorsAfter, _ = ring.Snapshot(0, 10)
	if errorsAfter != 0 {
		t.Fatalf("independent decode failure error count = %d, want 0", errorsAfter)
	}

	logStreamDecodeFailure(log, ctx, context.Canceled, errors.New("usage persistence failed"))
	_, _, _, errorsAfter, _ = ring.Snapshot(0, 10)
	if errorsAfter != 1 { // a lost usage record is a durable-write failure: ERROR
		t.Fatalf("observer failure error count = %d, want 1", errorsAfter)
	}
}
