package dag

import (
	"errors"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// flushControlNotices runs a control's notices once its write is done. Stop and
// cancel take no activation lock (see stopRun). A panic from the operation
// retains precedence over any observer panic.
func (s *Store) flushControlNotices(notices *[]func()) {
	prior := recover()
	defer func() {
		if prior != nil {
			panic(prior)
		}
	}()
	flushRunNotices(notices)
}

// runLock is the run's own write lock. It is taken before the registry lock
// and never while holding it.
func (s *Store) runLock(id seam.OpaqueID) *sync.Mutex {
	l, _ := s.runLocks.LoadOrStore(id, &sync.Mutex{})
	return l.(*sync.Mutex)
}

// mutate runs fn on a private copy of the run. Only if fn returns nil is the
// copy written to the run's file and swapped in; fn must not call the
// conversation store, which may call back into this Store.
func (s *Store) mutate(id seam.OpaqueID, fn func(*runDoc) error) (result error) {
	return s.mutateWithNotices(id, fn, nil)
}

// mutateWithNotices allows an outer owner to flush after releasing its own
// lock. The caller must flush the returned notices on success, error and panic.
//
// Writers of one run take turns on its run lock. The registry lock is held
// only to read the current copy and to swap the new one in: the clone, fn and
// the file write all happen outside it, so a slow write to one run never makes
// a read, a Stop of another run or a new run wait.
func (s *Store) mutateWithNotices(id seam.OpaqueID, fn func(*runDoc) error, deferred *[]func()) (result error) {
	var notices []func()
	var attemptedHere bool
	rl := s.runLock(id)
	rl.Lock()
	defer func() {
		original := recover()
		rl.Unlock()
		if original == nil && result != nil {
			result = &runWriteDispositionError{RunID: id, AttemptedHere: attemptedHere, Cause: result}
		}
		defer func() {
			if original != nil {
				panic(original)
			}
		}()
		if deferred != nil {
			*deferred = append(*deferred, notices...)
		} else {
			flushRunNotices(&notices)
		}
	}()
	s.mu.Lock()
	loadErr := s.loadLocked(&notices)
	r, ok := s.reg.runs[id]
	s.mu.Unlock()
	if loadErr != nil {
		return loadErr
	}
	if !ok {
		return invalid("run_missing", "The DAG run does not exist.")
	}
	c, err := cloneRun(r)
	if err != nil {
		return err
	}
	if err := fn(c); err != nil {
		if errors.Is(err, errNoChange) {
			return nil
		}
		return err
	}
	for mid, marker := range c.ControlReplay {
		if _, existed := r.ControlReplay[mid]; !existed && marker != nil {
			marker.Result.Revision = s.catalogRevision() + 1
		}
	}
	attempted, adopted, err := s.persistRunFile(c, r, &notices)
	attemptedHere = attempted
	if err != nil {
		cause := err.Error()
		effect := "the saved run is unchanged"
		if attempted {
			effect = "write outcome could not be read back"
		}
		notices = append(notices, func() {
			s.log.Error("dag run write failed", "module", "dag", "run_id", id, "error", cause, "effect", effect)
		})
		if adopted != nil {
			s.mu.Lock()
			s.reg.runs[id] = adopted
			s.reg.catalog++
			s.mu.Unlock()
		}
		return err
	}
	s.mu.Lock()
	s.reg.runs[id] = c
	s.reg.catalog++
	s.mu.Unlock()
	return nil
}
