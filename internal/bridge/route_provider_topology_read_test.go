package bridge

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type staleThenCurrentReader struct {
	staleReads int
	calls      int
}

func (r *staleThenCurrentReader) ReadProviderTopology(context.Context) (seam.ProviderTopology, error) {
	r.calls++
	if r.calls <= r.staleReads {
		return seam.ProviderTopology{}, seam.TypedError{Code: seam.CodeConfigStale, Message: "changed"}
	}
	return seam.ProviderTopology{ConfigRevision: uint64(r.calls)}, nil
}

// A read replies with the newer snapshot when config moves under it; it does not
// hand the page a refusal to retry itself.
func TestReadTopologyCurrentReadsAgainOnConfigChange(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	reader := &staleThenCurrentReader{staleReads: 2}
	view, err := readTopologyCurrent(context.Background(), reader, "op-1", log)
	if err != nil || view.ConfigRevision != 3 || reader.calls != 3 {
		t.Fatalf("view=%+v err=%v calls=%d, want the third (current) snapshot", view, err, reader.calls)
	}
	reader = &staleThenCurrentReader{staleReads: 100}
	if _, err := readTopologyCurrent(context.Background(), reader, "op-2", log); err == nil || reader.calls != topologyReadAttempts {
		t.Fatalf("err=%v calls=%d, want the failure after %d bounded attempts", err, reader.calls, topologyReadAttempts)
	}
}
