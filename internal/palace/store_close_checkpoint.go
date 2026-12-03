package palace

// store_close_checkpoint.go - a clean Close leaves no state frame in any
// journal (rollback safety for the wave 2 build, 61309bc1d). That build
// replays save and delete frames and refuses a journal holding any other
// action, so Close folds every journal that holds a state frame
// (journal_state_frames.go; graph frames, journal_graph_frames.go, count as
// state frames) into its snapshot. A database a crash left with
// state frames, not opened since, is loaded and folded too: starting this
// build once and closing it cleanly is the whole recovery before a rollback.
// After Close starts, a state commit checkpoints instead of appending a frame
// (stateFrameRefusedLocked), so nothing written later undoes this.

import (
	"errors"
	"fmt"
	"os"
	"sort"
	"time"
)

// The stages of one database's close checkpoint, which say what a failure
// means (closeCheckpointEffect).
const (
	closeStageRead       = "read_journal"
	closeStageCheckpoint = "checkpoint"
	closeStageVerify     = "verify"
)

func (s *Store) closeCheckpoints() error {
	hold := s.lockFor("close_checkpoint_names", "")
	s.ckpt.closing = true
	names := make([]string, 0, len(s.catalog))
	for name := range s.catalog {
		names = append(names, name)
	}
	hold.unlock()
	sort.Strings(names)
	s.ckpt.wg.Wait() // a background checkpoint finishes first
	var errs error
	for _, database := range names {
		stage := closeStageRead
		holds, err := s.journalHoldsStateFrames(database)
		if err == nil && holds {
			stage = closeStageCheckpoint
			if err = s.checkpointOffLock(database, "close"); err == nil {
				stage = closeStageRead // a failure to read it again is not a failure to fold
				if holds, err = s.journalHoldsStateFrames(database); err == nil && holds {
					stage = closeStageVerify
					err = errors.New("palace: the journal still holds state frames after the close checkpoint")
				}
			}
		}
		if err != nil {
			errs = errors.Join(errs, fmt.Errorf("palace: close checkpoint of %q: %w", database, err))
			if s.log != nil {
				s.log.Error("palace close left state frames in a journal", "module", "palace", "operation", "checkpoint",
					"database", database, "trigger", "close", "stage", stage, "error", err,
					"effect", closeCheckpointEffect(stage))
			}
		}
	}
	return errs
}

// closeCheckpointEffect says what is true after a close checkpoint failed at
// stage. It does not claim the journal holds state frames when this build
// could not read the journal to find out.
func closeCheckpointEffect(stage string) string {
	switch stage {
	case closeStageRead:
		return "this build cannot parse this journal, so it could not tell whether it holds state frames and changed nothing; " +
			"the journal needs the build that wrote it (or a build that can parse it) to open and close it cleanly"
	case closeStageCheckpoint:
		return "the journal holds state frames and this build could not fold them into the snapshot; " +
			"the wave 2 build refuses this database until this build opens and closes cleanly"
	default:
		return "the checkpoint reported success but the journal still holds state frames; " +
			"the wave 2 build refuses this database until this build opens and closes cleanly"
	}
}

// journalHoldsStateFrames answers from the published record, or, for a
// database not loaded or no longer recorded, by scanning its journal file
// (journal_frame_kind_scan.go: frame kinds only, payloads are checksummed and
// never decoded for save and delete frames).
func (s *Store) journalHoldsStateFrames(database string) (bool, error) {
	hold := s.lockFor("close_journal_state_frames", database)
	p := s.published[database]
	recorded := p != nil && s.engines[database] == p.snap && s.appendablePublishedLocked(database, p.snap) != nil
	frames := 0
	if recorded {
		frames = p.stateFrames
	}
	hold.unlock()
	if recorded {
		return frames > 0, nil
	}
	f, err := os.Open(journalPath(s.dir, database))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	started := time.Now()
	scan, err := scanJournalStateFrames(f)
	if s.log != nil {
		s.log.Debug("palace close scanned a journal for state frames", "module", "palace", "operation", "checkpoint",
			"database", database, "frames", scan.Frames, "state_frames", scan.StateFrames, "payload_bytes", scan.PayloadBytes,
			"probed_bytes", scan.ProbedBytes, "decoded_bytes", scan.DecodedBytes, "elapsed_ms", time.Since(started).Milliseconds(),
			"error", err)
	}
	if err != nil {
		return false, err
	}
	return scan.StateFrames > 0, nil
}
