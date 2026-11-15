package dag

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// releaseActivation flushes after the outer activation owner is released.
// A panic from the operation retains precedence over any observer panic.
func (s *Store) releaseActivation(notices *[]func()) {
	prior := recover()
	defer func() {
		if prior != nil {
			panic(prior)
		}
	}()
	s.activation.Unlock()
	flushRunNotices(notices)
}

// mutate runs fn on a private copy of the run. Only if fn returns nil is the
// copy written to the run's file and swapped in; fn must not call the
// conversation store, which may call back into this Store.
func (s *Store) mutate(id seam.OpaqueID, fn func(*runDoc) error) (result error) {
	return s.mutateWithNotices(id, fn, nil)
}

// mutateWithNotices allows an outer owner to flush after releasing its own
// lock. The caller must flush the returned notices on success, error and panic.
func (s *Store) mutateWithNotices(id seam.OpaqueID, fn func(*runDoc) error, deferred *[]func()) (result error) {
	var notices []func()
	var attemptedHere bool
	s.mu.Lock()
	defer func() {
		original := recover()
		s.mu.Unlock()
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
	if err := s.loadLocked(&notices); err != nil {
		return err
	}
	if err := s.unknownRunLocked(id); err != nil {
		return err
	}
	r, ok := s.reg.runs[id]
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
	for id, marker := range c.ControlReplay {
		if _, existed := r.ControlReplay[id]; !existed && marker != nil {
			marker.Result.Revision = s.reg.catalog + 1
		}
	}
	attempted, err := s.persistDeferredAttempt(c, &notices)
	attemptedHere = attempted
	if err != nil {
		cause := err.Error()
		effect := "writer was not entered"
		if attempted {
			effect = "write outcome is unconfirmed"
		}
		notices = append(notices, func() {
			s.log.Error("dag run write failed", "module", "dag", "run_id", id, "error", cause, "effect", effect)
		})
		return err
	}
	s.reg.runs[id] = c
	s.reg.catalog++
	return nil
}
