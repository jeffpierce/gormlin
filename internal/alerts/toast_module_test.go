package alerts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// lockedBuffer is a log sink the delivery goroutine and the test can share.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// refusingToasts is a native sink that is up but refuses every toast, the way
// Windows did at the 0.1.1190 boot ('The notification platform is unavailable').
type refusingToasts struct{}

func (refusingToasts) Available() bool { return true }
func (refusingToasts) Send(context.Context, ToastNotice) error {
	return errors.New("the notification platform is unavailable")
}

// A failed toast is logged with its module: a record without one makes the diag
// handler write a second WARN, 'diagnostic record missing module attribute'
// (seen 20:33:14 PT 2026-11-30 for record_message 'alerts toast failed',
// gormlin_bugs:501).
func TestToastFailedRecordCarriesModule(t *testing.T) {
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var logs lockedBuffer
	log := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	store := NewStore(h, quietLog())
	toast := NewToastDelivery(store, refusingToasts{}, log)
	if err := toast.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(toast.Close)
	store.Record(seam.AlertEvent{ID: "hold:m1", EventKind: seam.AlertTaskHolding, HoldID: "m1", RunID: "m1"})
	var failed map[string]any
	eventually(t, 2*time.Second, func() bool {
		for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
			var record map[string]any
			if json.Unmarshal([]byte(line), &record) == nil && record["msg"] == "alerts toast send failed" {
				failed = record
				return true
			}
		}
		return false
	}, "no 'alerts toast failed' record")
	if failed["level"] != "DEBUG" {
		t.Fatalf("one transient toast failure logged at %v, want DEBUG: %v", failed["level"], failed)
	}
	if failed["module"] != "alerts" {
		t.Fatalf("alerts toast failed has module %v, want alerts: %v", failed["module"], failed)
	}
}
