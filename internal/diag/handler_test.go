package diag

import (
	"context"
	"log/slog"
	"sync"
	"testing"
	"time"
)

type captureHandler struct {
	mu      sync.Mutex
	records []slog.Record
}

func (*captureHandler) Enabled(context.Context, slog.Level) bool { return true }

func (c *captureHandler) Handle(_ context.Context, record slog.Record) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.records = append(c.records, record.Clone())
	return nil
}

func (c *captureHandler) WithAttrs([]slog.Attr) slog.Handler { return c }
func (c *captureHandler) WithGroup(string) slog.Handler      { return c }

func (c *captureHandler) snapshot() []slog.Record {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]slog.Record(nil), c.records...)
}

func TestHandlerFiltersWarningsReceiptsAndAll(t *testing.T) {
	sink := new(captureHandler)
	h := New(sink) // default floor: warn
	h.SetModules([]string{"enabled"})
	logger := slog.New(h)

	logger.Info("off", AttrModule, "disabled")
	logger.Debug("on", AttrModule, "enabled")
	logger.Debug("debug other module", AttrModule, "disabled")
	logger.Warn("warning", AttrModule, "disabled")
	logger.Info("receipt", AttrModule, "disabled", AttrReceipt, true)

	records := sink.snapshot()
	if got, want := len(records), 3; got != want {
		t.Fatalf("filtered records = %v, want [on warning receipt]", messagesOf(records))
	}
	if records[0].Message != "on" || records[1].Message != "warning" || records[2].Message != "receipt" {
		t.Fatalf("records = %q, %q, %q", records[0].Message, records[1].Message, records[2].Message)
	}

	h.SetModules([]string{"all"})
	logger.Debug("all", AttrModule, "disabled")
	if got, want := len(sink.snapshot()), 4; got != want {
		t.Fatalf("all selection records = %d, want %d", got, want)
	}
}
func TestHandlerWithModulePropagation(t *testing.T) {
	sink := new(captureHandler)
	h := New(sink)
	h.SetModules([]string{"enabled"})
	logger := slog.New(h).With(AttrModule, "enabled")

	logger.Debug("propagated")
	if got := len(sink.snapshot()); got != 1 {
		t.Fatalf("With module records = %d, want 1", got)
	}
}

func TestHandlerWarnsOnceForModuleLessRecords(t *testing.T) {
	missingModuleWarning = sync.Once{}
	sink := new(captureHandler)
	h := New(sink)
	logger := slog.New(h)

	logger.Info("first missing")
	logger.Info("second missing")

	records := sink.snapshot()
	if got, want := len(records), 3; got != want {
		t.Fatalf("module-less records = %d, want %d (two originals plus one warning)", got, want)
	}
	warnings := 0
	for _, record := range records {
		if record.Level >= slog.LevelWarn {
			warnings++
			if record.Message != missingModuleMessage {
				t.Fatalf("unexpected warning message %q", record.Message)
			}
		}
	}
	if warnings != 1 {
		t.Fatalf("module-less warnings = %d, want 1", warnings)
	}
	if records[1].Message != "first missing" || records[2].Message != "second missing" {
		t.Fatalf("module-less originals = %q, %q", records[1].Message, records[2].Message)
	}
}

func TestHandlerWithGroupPreservesModule(t *testing.T) {
	sink := new(captureHandler)
	h := New(sink)
	h.SetModules([]string{"enabled"})
	logger := slog.New(h).With(AttrModule, "enabled").WithGroup("context")

	logger.LogAttrs(context.Background(), slog.LevelDebug, "grouped", slog.String("detail", "ok"))
	if got := len(sink.snapshot()); got != 1 {
		t.Fatalf("grouped propagated records = %d, want 1", got)
	}
}

func TestHandlerFanoutReturnsFirstError(t *testing.T) {
	wantErr := context.Canceled
	first := errorHandler{err: wantErr}
	second := &captureHandler{}
	h := New(first, second)
	h.SetModules([]string{"enabled"})

	record := slog.NewRecord(time.Time{}, slog.LevelDebug, "on", 0)
	record.AddAttrs(slog.String(AttrModule, "enabled"))
	if err := h.Handle(context.Background(), record); err != wantErr {
		t.Fatalf("Handle error = %v, want %v", err, wantErr)
	}
	if got := len(second.snapshot()); got != 1 {
		t.Fatalf("fanout records = %d, want 1", got)
	}
}

type errorHandler struct{ err error }

func (e errorHandler) Enabled(context.Context, slog.Level) bool  { return true }
func (e errorHandler) Handle(context.Context, slog.Record) error { return e.err }
func (e errorHandler) WithAttrs([]slog.Attr) slog.Handler        { return e }
func (e errorHandler) WithGroup(string) slog.Handler             { return e }
