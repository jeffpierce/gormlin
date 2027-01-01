package jobfiles

import (
	"context"
	"log/slog"
	"sort"
	"strings"
	"time"
)

type migrateTally struct {
	envelopes, files int
	bytes            int64
}

type migrateFailure struct{ file, cause string }

// migrateReceipt is what one migration pass did. It is filled by one goroutine (moves are sequential).
type migrateReceipt struct {
	perKind  map[string]*migrateTally
	bulk     []string // "jobs -> jobs/command (6669 envelopes, 13000 files)"
	failures []migrateFailure
	left     []migrateFailure // files whose job could not be told; they stay where they are
	readMS   int64            // reading the envelopes' kinds
	bulkMS   int64            // the folder renames
	movesMS  int64            // the single-file moves
	resumed  bool             // a pass interrupted earlier was finished
}

func newMigrateReceipt() *migrateReceipt { return &migrateReceipt{perKind: map[string]*migrateTally{}} }

func (r *migrateReceipt) moved(kind string, f flatFile) {
	t := r.perKind[kind]
	if t == nil {
		t = &migrateTally{}
		r.perKind[kind] = t
	}
	t.files++
	t.bytes += f.size
	if f.ext == "" {
		t.envelopes++
	}
}

func (r *migrateReceipt) fail(f flatFile, cause string, left bool) {
	row := migrateFailure{file: flatRel(f), cause: cause}
	if left {
		r.left = append(r.left, row)
	} else {
		r.failures = append(r.failures, row)
	}
}

func (r *migrateReceipt) log(log *slog.Logger, flat int, elapsed time.Duration) {
	kinds := make([]string, 0, len(r.perKind))
	moved, envelopes, total := 0, 0, int64(0)
	for kind, t := range r.perKind {
		kinds = append(kinds, kind)
		moved, envelopes, total = moved+t.files, envelopes+t.envelopes, total+t.bytes
	}
	sort.Strings(kinds)
	for _, kind := range kinds {
		t := r.perKind[kind]
		log.Info("jobs layout migration moved a kind", "module", "jobs", "receipt", true, "kind", kind,
			"envelopes", t.envelopes, "files", t.files, "bytes", t.bytes, "to", KindFolder(kind)+" and "+KindArchiveFolder(kind))
	}
	const shown = 50
	for i, f := range r.failures {
		if i == shown {
			break
		}
		log.Warn("jobs layout migration could not move a file", "module", "jobs", "file", f.file, "cause", f.cause,
			"effect", "the file stays where it is; the move is tried again at the next start")
	}
	for i, f := range r.left {
		if i == shown {
			break
		}
		log.Warn("job file found in the old flat layout", "module", "jobs", "file", f.file, "cause", f.cause,
			"effect", "Gormlin does not read it there; it is kept for recovery and named again at every start")
	}
	level := slog.LevelInfo
	if len(r.failures)+len(r.left) > 0 {
		level = slog.LevelWarn
	}
	log.Log(context.Background(), level, "jobs layout migration finished", "module", "jobs", "receipt", true, "flat_files", flat,
		"moved", moved, "envelopes", envelopes, "bytes", total, "kinds", strings.Join(kinds, ","), "folder_renames", strings.Join(r.bulk, "; "),
		"failed", len(r.failures), "left_unknown", len(r.left), "resumed", r.resumed,
		"read_kinds_ms", r.readMS, "folder_renames_ms", r.bulkMS, "file_moves_ms", r.movesMS, "elapsed_ms", elapsed.Milliseconds())
}
