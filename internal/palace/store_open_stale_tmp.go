package palace

// store_open_stale_tmp.go - clearing the temp files an earlier process left
// behind (gormlin_bugs:583, :605).
//
// A checkpoint encodes a whole snapshot into a temp (checkpointTempPath) and a
// journal rewrite goes through one too (journalTempPath, atomicWriteSync);
// each renames or removes its own temp. A process that dies in between, or a
// removal that failed because another process held the file, leaves a temp
// that nothing reads, and no later write reuses its name. Open removes every
// file parsePalaceTemp accepts (palace_temp_names.go), and nothing else.
//
// Nothing can be writing such a file when Open calls this. Only methods of a
// *Store write them: checkpoints after an append or a whole-state commit
// (journal_checkpoint_offlock.go, journal_checkpoint.go) or at Close
// (store_close_checkpoint.go), and journal rewrites from an append, a
// checkpoint or a replay at load. Open has not returned its Store yet, so none
// of these can exist for it. Open calls this straight after the
// Store is built, before the catalog loads and before createLocked or the
// citation sweep can load or append. The directory is the Store's alone: this
// repo has no second owner of a palace directory (not observed across
// processes; the caller holds one Store per directory).

import (
	"os"
	"path/filepath"
)

// removeStaleTemp is os.Remove; a test replaces it to fail one.
var removeStaleTemp = os.Remove

// removeStaleTemps deletes every regular file in the data directory whose
// name parsePalaceTemp accepts. It never touches a snapshot, a journal, the
// catalog, a directory or any other file. Each removal is one INFO; a file
// that cannot be removed is a WARN and Open goes on, and so does a directory
// that cannot be listed.
func (s *Store) removeStaleTemps() {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		s.log.Warn("palace leftover temp scan failed", "module", "palace", "operation", "open", "dir", s.dir, "error", err,
			"effect", "leftover temp files, if any, stay on disk until an Open can list the directory")
		return
	}
	for _, e := range entries {
		temp, ok := parsePalaceTemp(e.Name())
		if !ok || !e.Type().IsRegular() {
			continue
		}
		path := filepath.Join(s.dir, e.Name())
		attrs := []any{"module", "palace", "operation", "open", "database", temp.database, "written_by", temp.writer, "path", path}
		if info, err := e.Info(); err != nil {
			attrs = append(attrs, "stat_error", err)
		} else {
			attrs = append(attrs, "bytes", info.Size())
		}
		if err := removeStaleTemp(path); err != nil {
			s.log.Warn("palace leftover temp file not removed", append(attrs, "error", err,
				"effect", "left on disk; no write reuses its name; the next Open tries again")...)
			continue
		}
		s.log.Info("palace leftover temp file removed", append(attrs, "cause", "left_by_an_earlier_process")...)
	}
}
