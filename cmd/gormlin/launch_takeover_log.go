package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
)

// successorLogName is the log a successor or second launch writes while it
// waits for the running owner to release the profile. It is a SIBLING of
// gormlin.log.jsonl on purpose: the owner's retained file sink rotates and
// prunes gormlin.log.jsonl by renaming it, and a second process appending to
// the same path would block that rename on Windows (and interleave lines).
// The retention scan only touches names that extend gormlin.log.jsonl, so this
// file is never pruned by it; it is capped here instead.
const successorLogName = "restart-successor.log.jsonl"
const successorLogMaxBytes = 1 << 20

// openSuccessorLog returns a logger that writes every record at INFO and above
// to <root>/logs/restart-successor.log.jsonl (append) and to early. The
// returned close function ends the file handle. If the file cannot be opened
// the real cause is logged on early and early is returned unchanged.
func openSuccessorLog(root string, early *slog.Logger) (*slog.Logger, func()) {
	dir := filepath.Join(root, "logs")
	path := filepath.Join(dir, successorLogName)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		early.Warn("takeover log unavailable", "module", "singleinstance", "effect", "wait_progress_is_not_written_to_a_file", "path", path, "error", err.Error())
		return early, func() {}
	}
	if info, err := os.Stat(path); err == nil && info.Size() > successorLogMaxBytes {
		if err := os.Rename(path, path+".1"); err != nil {
			early.Warn("takeover log rotation failed", "module", "singleinstance", "path", path, "error", err.Error())
		}
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		early.Warn("takeover log unavailable", "module", "singleinstance", "effect", "wait_progress_is_not_written_to_a_file", "path", path, "error", err.Error())
		return early, func() {}
	}
	fileHandler := slog.NewJSONHandler(file, &slog.HandlerOptions{Level: slog.LevelInfo})
	logger := slog.New(teeHandler{fileHandler, early.Handler()}).With("pid", os.Getpid(), "log", successorLogName)
	return logger, func() { _ = file.Close() }
}

// teeHandler sends each record to both handlers, each applying its own level.
type teeHandler struct{ a, b slog.Handler }

func (t teeHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return t.a.Enabled(ctx, level) || t.b.Enabled(ctx, level)
}

func (t teeHandler) Handle(ctx context.Context, record slog.Record) error {
	var first error
	for _, h := range []slog.Handler{t.a, t.b} {
		if h.Enabled(ctx, record.Level) {
			if err := h.Handle(ctx, record.Clone()); err != nil && first == nil {
				first = err
			}
		}
	}
	return first
}

func (t teeHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return teeHandler{t.a.WithAttrs(attrs), t.b.WithAttrs(attrs)}
}

func (t teeHandler) WithGroup(name string) slog.Handler {
	return teeHandler{t.a.WithGroup(name), t.b.WithGroup(name)}
}

// markerOwnerPID reads the pid the running owner recorded in logs/last-exit.json.
// It is the fallback when the owner's pipe did not answer, so it is only a
// candidate: the caller checks the process image before offering to end it.
func markerOwnerPID(root string) uint32 {
	raw, err := os.ReadFile(filepath.Join(root, "logs", exitMarkerName))
	if err != nil {
		return 0
	}
	var m struct {
		PID int `json:"pid"`
	}
	if json.Unmarshal(raw, &m) != nil || m.PID <= 0 {
		return 0
	}
	return uint32(m.PID)
}
