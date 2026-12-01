package office

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"
)

type recordSink struct {
	mu      sync.Mutex
	records []slog.Record
}

func (s *recordSink) Enabled(context.Context, slog.Level) bool { return true }
func (s *recordSink) Handle(_ context.Context, r slog.Record) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.records = append(s.records, r)
	return nil
}
func (s *recordSink) WithAttrs([]slog.Attr) slog.Handler { return s }
func (s *recordSink) WithGroup(string) slog.Handler      { return s }

func (s *recordSink) find(msg string) (slog.Record, map[string]any, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.records {
		if r.Message != msg {
			continue
		}
		attrs := map[string]any{}
		r.Attrs(func(a slog.Attr) bool { attrs[a.Key] = a.Value.Any(); return true })
		return r, attrs, true
	}
	return slog.Record{}, nil, false
}

func captureLogs(t *testing.T) *recordSink {
	t.Helper()
	sink := &recordSink{}
	previous := slog.Default()
	slog.SetDefault(slog.New(sink))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return sink
}

func requireInfoReceipt(t *testing.T, sink *recordSink, msg string) {
	t.Helper()
	record, attrs, ok := sink.find(msg)
	if !ok {
		t.Fatalf("no %q record was logged", msg)
	}
	if record.Level != slog.LevelInfo {
		t.Errorf("%q logged at %s, want INFO", msg, record.Level)
	}
	if attrs["receipt"] != true {
		t.Errorf("%q has receipt=%v, want true", msg, attrs["receipt"])
	}
	if cause, _ := attrs["cause"].(string); strings.TrimSpace(cause) == "" {
		t.Errorf("%q has no cause: %v", msg, attrs)
	}
}

func TestPreviewFailureIsLoggedAtInfoWithReceipt(t *testing.T) {
	sink := captureLogs(t)
	if _, err := RenderPresentation(context.Background(), "pptx", strings.NewReader("not a zip")); err == nil {
		t.Fatal("garbage input rendered")
	}
	requireInfoReceipt(t, sink, "office artifact preview failed")
}

func TestPresentationShapeDeadlineIsLoggedAtInfoWithReceipt(t *testing.T) {
	sink := captureLogs(t)
	ctx := &expiresAfterChecks{limit: 1}
	z := &archive{ctx: ctx, entries: map[string][]byte{}}
	if !checkPPTContext(z) {
		t.Fatal("expired context did not stop rendering")
	}
	requireInfoReceipt(t, sink, "office presentation rendering stopped at shape deadline")
}
