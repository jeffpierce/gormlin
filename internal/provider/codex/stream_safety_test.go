package codex

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type capturedRecord struct {
	level slog.Level
	msg   string
	attrs map[string]string
}

type captureHandler struct {
	mu      *sync.Mutex
	records *[]capturedRecord
}

func (h captureHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h captureHandler) WithAttrs([]slog.Attr) slog.Handler       { return h }
func (h captureHandler) WithGroup(string) slog.Handler            { return h }
func (h captureHandler) Handle(_ context.Context, r slog.Record) error {
	rec := capturedRecord{level: r.Level, msg: r.Message, attrs: map[string]string{}}
	r.Attrs(func(a slog.Attr) bool { rec.attrs[a.Key] = a.Value.String(); return true })
	h.mu.Lock()
	*h.records = append(*h.records, rec)
	h.mu.Unlock()
	return nil
}

// One Sol review turn sent 55 model/safetyBuffering/updated notifications in
// about a second and each became a WARN in Diagnostics (op d12f697f, Mon
// 2026-11-30 14:12 PT). Through the real dispatch (observeExtra) the turn now
// logs no WARN, one INFO with the payload shape and no string content, and
// records the evidence once.
func TestSafetyBufferingIsNotAWarning(t *testing.T) {
	var records []capturedRecord
	evidence := []seam.Evidence{}
	turn := turnEmitter{a: &Adapter{}, log: slog.New(captureHandler{mu: &sync.Mutex{}, records: &records}),
		session:  &seam.ProviderSession{ProviderSessionID: "thread", ProviderTurnID: "turn"},
		evidence: &evidence, signals: newTurnSignals()}
	params := json.RawMessage(`{"threadId":"thread","turnId":"turn","buffering":true,"note":"secret words here","bytes":42}`)
	for i := 0; i < 55; i++ {
		handled, err := turn.observeExtra(InboundMessage{Method: "model/safetyBuffering/updated", Params: params})
		if !handled || err != nil {
			t.Fatalf("notification %d: handled=%v err=%v", i, handled, err)
		}
	}
	infos := 0
	for _, rec := range records {
		if rec.level >= slog.LevelWarn {
			t.Fatalf("safety buffering logged at %s: %q %v", rec.level, rec.msg, rec.attrs)
		}
		if rec.level == slog.LevelInfo {
			infos++
			shape := rec.attrs["params_shape"]
			if strings.Contains(shape, "secret") || !strings.Contains(shape, "buffering=true") ||
				!strings.Contains(shape, "note=string(17)") || !strings.Contains(shape, "bytes=42") {
				t.Fatalf("params_shape = %q", shape)
			}
		}
	}
	if infos != 1 {
		t.Fatalf("INFO records = %d, want 1", infos)
	}
	if len(evidence) != 1 {
		t.Fatalf("evidence entries = %d, want 1", len(evidence))
	}
	if turn.signals.safetyBuffering != 55 {
		t.Fatalf("count = %d, want 55", turn.signals.safetyBuffering)
	}
}
