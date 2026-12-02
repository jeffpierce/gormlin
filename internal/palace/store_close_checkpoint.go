package palace

// store_close_checkpoint.go — a clean Close leaves no state frame in any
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
)

func (s *Store) closeCheckpoints() error {
	s.mu.Lock()
	s.ckpt.closing = true
	names := make([]string, 0, len(s.catalog))
	for name := range s.catalog {
		names = append(names, name)
	}
	s.mu.Unlock()
	sort.Strings(names)
	s.ckpt.wg.Wait() // a background checkpoint finishes first
	var errs error
	for _, database := range names {
		holds, err := s.journalHoldsStateFrames(database)
		if err == nil && holds {
			if err = s.checkpointOffLock(database, "close"); err == nil {
				if holds, err = s.journalHoldsStateFrames(database); err == nil && holds {
					err = errors.New("palace: the journal still holds state frames after the close checkpoint")
				}
			}
		}
		if err != nil {
			errs = errors.Join(errs, fmt.Errorf("palace: close checkpoint of %q: %w", database, err))
			if s.log != nil {
				s.log.Error("palace close left state frames in a journal", "module", "palace", "operation", "checkpoint",
					"database", database, "trigger", "close", "error", err,
					"effect", "the wave 2 build refuses this database until this build opens and closes cleanly")
			}
		}
	}
	return errs
}

// journalHoldsStateFrames answers from the published record, or, for a
// database not loaded or no longer recorded, by parsing its journal file.
func (s *Store) journalHoldsStateFrames(database string) (bool, error) {
	s.mu.Lock()
	p := s.published[database]
	recorded := p != nil && s.engines[database] == p.snap && s.appendablePublishedLocked(database, p.snap) != nil
	frames := 0
	if recorded {
		frames = p.stateFrames
	}
	s.mu.Unlock()
	if recorded {
		return frames > 0, nil
	}
	raw, err := os.ReadFile(journalPath(s.dir, database))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	_, parsed, _, _, err := parseJournal(raw)
	if err != nil {
		return false, err
	}
	return countStateFrames(parsed) > 0, nil
}
