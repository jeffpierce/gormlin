package palace

import (
	"os"
	"path/filepath"
)

func (s *Store) journalDiagnostic(operation, database string, frame journalFrame, bytes int, outcome, cause string) {
	if s == nil || s.log == nil {
		return
	}
	args := []any{"module", "palace", "operation", operation, "database", database, "command_id", frame.CommandID,
		"action", frame.Action, "sequence", frame.Sequence, "memory_id", frame.Memory.ID,
		"bytes_written", bytes, "snapshot_path", filepath.Join(s.dir, database+".gob"),
		"journal_path", journalPath(s.dir, database), "outcome", outcome, "cause", cause}
	if outcome == "failed" {
		s.log.Error("palace journal", append(args, "effect", "the write is not durable; the engine is reloaded from disk")...)
		return
	}
	s.log.Info("palace journal", args...)
}

func (s *Store) journalCheckpointDiagnostic(database string, frame journalFrame) {
	if s == nil || s.log == nil {
		return
	}
	snapshot := fileBytes(filepath.Join(s.dir, database+".gob"))
	wal := fileBytes(journalPath(s.dir, database))
	s.log.Info("palace journal checkpoint", "module", "palace", "operation", "checkpoint", "database", database,
		"sequence", frame.Sequence, "snapshot_path", filepath.Join(s.dir, database+".gob"), "snapshot_bytes", snapshot,
		"journal_path", journalPath(s.dir, database), "journal_bytes", wal, "outcome", "committed")
}

func fileBytes(path string) int64 {
	info, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return info.Size()
}
