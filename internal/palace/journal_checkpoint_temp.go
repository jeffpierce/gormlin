package palace

// journal_checkpoint_temp.go - the temp file an off-lock checkpoint encodes
// its snapshot into, and its removal.
//
// Every checkpoint attempt writes a temp of its own,
// <db>.<sequence>-<nonce>.gob.checkpoint.tmp. On Windows another process
// (antivirus, an indexer) can hold a temp open without delete sharing; it then
// cannot be removed when its checkpoint is abandoned or fails, and a later
// attempt reusing the name would encode into that file and fail to rename it
// over <db>.gob, so Close would leave state frames behind (review of
// a2a38490f). With its own name the next attempt does not touch the leftover.
// A removal that fails is one WARN. The name is built by checkpointTempPath
// (palace_temp_names.go), whose matcher Open's leftover cleanup and Backup use,
// so the next Open removes it; it never ends in .gob, so it is never read as a
// database.

import (
	"errors"
	"io/fs"
	"os"
)

// removeCheckpointTemp removes a checkpoint temp. A temp already gone is not
// an error; any other failure is returned as it came.
func removeCheckpointTemp(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// checkpointTempLeft is the one WARN for a checkpoint temp that could not be
// removed (err from removeCheckpointTemp); nil logs nothing. It comes on top
// of the abandon INFO or the failure ERROR of the same attempt.
func (s *Store) checkpointTempLeft(database, trigger, path string, err error) {
	if err == nil || s == nil || s.log == nil {
		return
	}
	s.log.Warn("palace checkpoint temp file not removed", "module", "palace", "operation", "checkpoint",
		"database", database, "trigger", trigger, "path", path, "error", err,
		"effect", "left on disk; later checkpoints use new temp names; removed at the next Open")
}
