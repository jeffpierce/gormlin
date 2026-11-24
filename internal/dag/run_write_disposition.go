package dag

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) persist(r *runDoc) error {
	var notices []func()
	defer func() {
		original := recover()
		defer func() {
			if original != nil {
				panic(original)
			}
		}()
		flushRunNotices(&notices)
	}()
	return s.persistDeferred(r, &notices)
}

func flushRunNotices(notices *[]func()) {
	var firstPanic any
	for _, notice := range *notices {
		func() {
			defer func() {
				if value := recover(); value != nil && firstPanic == nil {
					firstPanic = value
				}
			}()
			notice()
		}()
	}
	if firstPanic != nil {
		panic(firstPanic)
	}
}

// runWriteDispositionError describes this invocation, not an error nested in
// its cause. A true value means the writer may have changed the saved run;
// false means this invocation did not enter it.
type runWriteDispositionError struct {
	RunID         seam.OpaqueID
	AttemptedHere bool
	Cause         error
}

func (e *runWriteDispositionError) Error() string { return e.Cause.Error() }

func (e *runWriteDispositionError) Unwrap() error {
	if e.AttemptedHere {
		return errors.Join(held("run_write_unconfirmed", "The run's saved change could not be confirmed. Keep the worktree and other resources until you can see which change was saved."), e.Cause)
	}
	return e.Cause
}
