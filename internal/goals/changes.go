package goals

import "github.com/jeffpierce/gormlin/internal/statewatch"

// Subscribe returns a signal raised whenever a goal file is written: every
// change to a goal's state, decisions, memberships or children is saved
// through save (or the boot interruption pass), which raises it. Clearing an
// in-flight Stop also raises it so waiters can recheck after a failed save.
func (s *Store) Subscribe() *statewatch.Signal {
	return s.watch.Subscribe()
}

// written reports a goal file write.
func (s *Store) written() { s.watch.WakeAll() }
