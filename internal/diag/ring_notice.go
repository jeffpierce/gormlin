package diag

import (
	"errors"
	"log/slog"
	"slices"
)

// KeyNotice names a lasting condition a WARN tells the person about, such as a
// local service that is not running. Recent problems holds one row per notice:
// a newer one replaces it, and a LogDurable line that names it takes it out.
// The log keeps every line.
const KeyNotice = "open_notice"

// NoticedCause is the cause of a failure an open notice already reports: the
// local Ollama is not running (internal/ollamalocal, which gives it only while
// it shows the notice). A WARN with this cause (cause or error_cause) and the
// end of a unit that failed with ErrNoticed are INFO, written whatever the log
// floor.
const NoticedCause = "ollama_not_running"

var ErrNoticed = errors.New("Ollama is not running")

// lowerNoticed makes a WARN about NoticedCause the INFO line it is.
func lowerNoticed(r slog.Record) slog.Record {
	r = r.Clone()
	r.Level = slog.LevelInfo
	r.AddAttrs(slog.String("reported_by", KeyNotice), slog.Bool("durable", true))
	return r
}

func (r *Ring) endNotice(notice string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.dropNoticeLocked(notice)
	r.changed()
}

func (r *Ring) dropNoticeLocked(notice string) {
	if notice != "" {
		r.current = slices.DeleteFunc(r.current, func(e Entry) bool { return e.Attrs[KeyNotice] == notice })
	}
}
