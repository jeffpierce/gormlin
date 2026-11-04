package usagelog

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

// ReplayMonths bounds how many month files are read at startup (the newest
// are kept). Older months stay on disk untouched; the replay says so.
const ReplayMonths = 24

// Log appends lines to the month file of their time and replays them at boot.
type Log struct {
	files *filestore.Store
	log   *slog.Logger
	mu    sync.Mutex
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
func (l *Log) Append(line Line) error {
	if line.At.IsZero() {
		return fmt.Errorf("usage line of kind %q has no time", line.Kind)
	}
	path := Path(line.At)
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.files.AppendJSONL(path, line); err != nil {
		l.log.Error("usage: append failed", "effect", "this usage line was not written to the log; it is lost from history", "module", "usage", "path", path, "kind", line.Kind, "decision", "not_written", "cause", err.Error())
		return err
	}
	l.log.Debug("usage: line appended", "module", "usage", "path", path, "kind", line.Kind, "decision", "written")
	return nil
}

// Replay calls visit with every readable line, oldest first. An unreadable
// file or line is logged with its cause and skipped; startup never refuses.
func (l *Log) Replay(visit func(Line)) {
	names, err := l.files.List("usage", ".jsonl")
	if err != nil {
		l.log.Error("usage: month files unreadable", "effect", "no usage history is loaded this run", "module", "usage", "path", "usage", "decision", "skipped", "cause", err.Error())
		return
	}
	if len(names) > ReplayMonths {
		l.log.Warn("usage: older month files not loaded", "effect", "older months of usage are not loaded into history", "module", "usage", "path", "usage", "decision", "skipped",
			"files", len(names), "loaded", ReplayMonths, "bound", ReplayMonths)
		names = names[len(names)-ReplayMonths:]
	}
	for _, name := range names {
		if !strings.HasSuffix(name, ".jsonl") {
			continue
		}
		path := "usage/" + name
		count, bad := 0, 0
		err := l.files.ReadJSONL(path, func(raw []byte) error {
			var line Line
			if err := json.Unmarshal(raw, &line); err != nil {
				bad++
				l.log.Warn("usage: line unreadable", "module", "usage", "path", path, "decision", "skipped", "cause", err.Error())
				return nil
			}
			count++
			visit(line)
			return nil
		})
		if err != nil {
			l.log.Error("usage: month file unreadable", "module", "usage", "path", path, "decision", "stopped_file", "cause", err.Error())
		}
		l.log.Info("usage: month replayed", "module", "usage", "path", path, "lines", count, "skipped", bad)
	}
}
