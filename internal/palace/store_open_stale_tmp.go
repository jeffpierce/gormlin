package palace

// store_open_stale_tmp.go - clearing what a crashed off-lock checkpoint left
// behind (gormlin_bugs:583).
//
// checkpointOffLock encodes a whole snapshot into "<db>.gob.checkpoint.tmp"
// (journal_checkpoint_offlock.go:131) and renames or removes it itself. A
// process that dies in between leaves a snapshot-sized file that nothing
// reads and nothing removes until that database's next checkpoint.
//
// Nothing can be writing such a file when Open calls this. Only
// checkpointOffLock creates it; it is reached from maybeCheckpointLocked
// (journal_append_published.go:98, journal_store.go:198, both on a Store
// append) and from the Close checkpoint (store_close_checkpoint.go:35). All are
// methods of a *Store, and Open has not returned its Store yet, so no append
// and no Close can exist for it. Open calls this straight after the Store is
// built, before the catalog loads and before createLocked or the citation
// sweep can append. The directory is the Store's alone: this repo has no
// second owner of a palace directory (not observed across processes; the
// caller holds one Store per directory).

import (
	"os"
	"path/filepath"
	"strings"
)

const staleCheckpointTempSuffix = ".gob.checkpoint.tmp"

// removeStaleCheckpointTemp is os.Remove; a test replaces it to fail one.
var removeStaleCheckpointTemp = os.Remove

// removeStaleCheckpointTemps deletes every "*.gob.checkpoint.tmp" regular file
// in the data directory. It never touches "<db>.gob", a journal or anything
// else. A file that cannot be removed is a WARN and Open goes on; so does a
// directory that cannot be listed.
func (s *Store) removeStaleCheckpointTemps() {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		s.log.Warn("palace stale checkpoint temp scan failed; leftovers, if any, stay until the next checkpoint of their database",
			"module", "palace", "operation", "open", "dir", s.dir, "error", err)
		return
	}
	for _, e := range entries {
		name := e.Name()
		if !e.Type().IsRegular() || !strings.HasSuffix(name, staleCheckpointTempSuffix) {
			continue
		}
		database := strings.TrimSuffix(name, staleCheckpointTempSuffix)
		var bytes int64 = -1
		if info, err := e.Info(); err == nil {
			bytes = info.Size()
		}
		if err := removeStaleCheckpointTemp(filepath.Join(s.dir, name)); err != nil {
			s.log.Warn("palace stale checkpoint temp not removed; it stays until the next checkpoint of its database",
				"module", "palace", "operation", "open", "database", database, "bytes", bytes, "error", err)
			continue
		}
		s.log.Info("palace stale checkpoint temp removed", "module", "palace", "operation", "open",
			"database", database, "bytes", bytes, "cause", "left_by_interrupted_checkpoint")
	}
}
