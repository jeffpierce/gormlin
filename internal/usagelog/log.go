package usagelog

import (
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

// ReplayMonths bounds how many month files are read at startup (the newest
// are kept). Older months stay on disk untouched; the replay says so.
const ReplayMonths = 24

// maxHeldLines bounds the lines kept in memory after their month file refused
// them. At the bound the oldest is dropped with its own ERROR, so a file someone
// holds open for good costs memory, never the process.
const maxHeldLines = 64

// Log appends lines to the month file of their time and replays them at boot.
type Log struct {
	files *filestore.Store
	log   *slog.Logger
	mu    sync.Mutex
	// held are lines whose month file refused the append even after
	// filestore's bounded sharing retry. Every later Append retries them, in
	// arrival order, before writing its own line.
	held []heldLine
}

// heldLine is a line the month file would not take, when it started waiting and
// the cause that kept it.
type heldLine struct {
	line      Line
	at        time.Time
	cause     string
	uncertain bool
}

func New(files *filestore.Store, log *slog.Logger) *Log {
	if log == nil {
		log = slog.Default()
	}
	return &Log{files: files, log: log}
}

// Path is the data-root-relative file a line at time at belongs to.
func Path(at time.Time) string { return "usage/" + at.UTC().Format("2006-01") + ".jsonl" }

// Append writes one line. The caller names the line's time in line.At.
//
// It reports whether the line reached its month file now. A line that file
// refuses after filestore's bounded retry is held in memory and retried before
// every later Append, so a finished turn is never failed by the bookkeeping
// (gormlin_bugs:434); written is false and err is nil then, and the held line is
// recorded once here with its identity. An err means the line could not even be
// held.
func (l *Log) Append(line Line) (written bool, err error) {
	if line.At.IsZero() {
		return false, fmt.Errorf("usage line of kind %q has no time", line.Kind)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.held) > 0 {
		if err := l.flushHeld(); err != nil {
			l.hold(line, err, false)
			return false, nil
		}
	}
	path := Path(line.At)
	if err := l.files.AppendJSONL(path, line); err != nil {
		var uncertain *filestore.AppendUncertainError
		l.hold(line, err, errors.As(err, &uncertain))
		return false, nil
	}
	l.log.Debug("usage: line appended", "module", "usage", "path", path, "kind", line.Kind, "decision", "written")
	return true, nil
}

// AppendRequired is for operator-entered evidence: it succeeds only when the
// exact line is present and never puts a refused line in the held queue.
func (l *Log) AppendRequired(line Line) error {
	if line.At.IsZero() {
		return fmt.Errorf("usage line of kind %q has no time", line.Kind)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	path := Path(line.At)
	if len(l.held) > 0 {
		if err := l.flushHeld(); err != nil {
			return l.refuseRequired(line, path, err)
		}
	}
	if err := l.files.AppendJSONL(path, line); err != nil {
		var uncertain *filestore.AppendUncertainError
		if errors.As(err, &uncertain) {
			found, checkErr := l.files.ContainsJSONL(path, line)
			if checkErr == nil && found {
				l.log.Info("usage: uncertain required line found", "module", "usage", "path", path, "kind", line.Kind, "decision", "written", "cause", err.Error())
				return nil
			}
			if checkErr != nil {
				err = fmt.Errorf("%w; reconcile uncertain append: %v", err, checkErr)
			}
		}
		return l.refuseRequired(line, path, err)
	}
	l.log.Debug("usage: line appended", "module", "usage", "path", path, "kind", line.Kind, "decision", "written")
	return nil
}

func (l *Log) refuseRequired(line Line, path string, cause error) error {
	fields := []any{"module", "usage", "path", path, "kind", line.Kind, "decision", "refused", "cause", cause.Error(), "receipt", true}
	fields = append(fields, line.identity().fields()...)
	l.log.Error("usage: required append failed", fields...)
	return fmt.Errorf("usage log %s: %w", path, cause)
}

// hold keeps a refused line for the next Append and records the loss: which line,
// whose it was, and that it is lost if the process exits before a later write
// takes it.
func (l *Log) hold(line Line, cause error, uncertain bool) {
	a := line.identity()
	fields := []any{"module", "usage", "path", Path(line.At), "kind", line.Kind, "decision", "not_written"}
	fields = append(fields, a.fields()...)
	fields = append(fields, "held_lines", len(l.held)+1, "retry", "before the next usage write",
		"effect", "this usage line is not in the month file; it is held in memory and retried before the next usage write, and lost if Gormlin exits first",
		"cause", cause.Error())
	if len(l.held) >= maxHeldLines {
		dropped := l.held[0]
		l.held = l.held[1:]
		droppedFields := []any{"module", "usage", "path", Path(dropped.line.At), "kind", dropped.line.Kind, "bound", maxHeldLines}
		droppedFields = append(droppedFields, dropped.line.identity().fields()...)
		droppedFields = append(droppedFields, "effect", "this usage line is lost from history", "cause", dropped.cause)
		l.log.Error("usage: append failed and the held lines reached their bound", droppedFields...)
	}
	l.held = append(l.held, heldLine{line: line, at: time.Now(), cause: cause.Error(), uncertain: uncertain})
	l.log.Error("usage: append failed", fields...)
}

// flushHeld writes the held lines in the order they arrived. The first line that
// cannot be written stops the flush and the rest stay held, so the month file
// never receives a later line ahead of an earlier one.
func (l *Log) flushHeld() error {
	for len(l.held) > 0 {
		held := l.held[0]
		path := Path(held.line.At)
		if held.uncertain {
			found, err := l.files.ContainsJSONL(path, held.line)
			if err != nil {
				return err
			}
			if found {
				l.held = l.held[1:]
				fields := []any{"module", "usage", "path", path, "kind", held.line.Kind, "decision", "already_present", "cause", held.cause}
				l.log.Info("usage: uncertain held line already present", append(fields, held.line.identity().fields()...)...)
				continue
			}
		}
		if err := l.files.AppendJSONL(path, held.line); err != nil {
			var uncertain *filestore.AppendUncertainError
			held.uncertain = errors.As(err, &uncertain)
			l.held[0] = held
			return err
		}
		l.held = l.held[1:]
		fields := []any{"module", "usage", "path", path, "kind", held.line.Kind, "decision", "written",
			"outcome", "previously held line written", "held_ms", time.Since(held.at).Milliseconds(), "held_cause", held.cause}
		l.log.Info("usage: held line appended", append(fields, held.line.identity().fields()...)...)
	}
	return nil
}

// lineIdentity names the record a log line is about, so an operator can tell
// which request lost its line without reading the file.
type lineIdentity struct {
	attempt   string
	operation string
}

func (i lineIdentity) fields() []any {
	if i.attempt == "" && i.operation == "" {
		return nil
	}
	return []any{"attempt_id", i.attempt, "operation_id", i.operation}
}

func (l Line) identity() lineIdentity {
	if l.Request == nil {
		return lineIdentity{}
	}
	return lineIdentity{attempt: string(l.Attempt), operation: string(l.Operation)}
}
