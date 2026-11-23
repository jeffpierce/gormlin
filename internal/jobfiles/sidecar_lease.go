package jobfiles

import (
	"context"
	"errors"
	"sync"
)

// BeginSidecarMutation reserves this job's placement and resolves the
// data-root-relative sidecar path without retaining the Jobs mutex during I/O.
// The caller must revalidate its exact owner/attempt after registration and
// call finish on every path, including panic. This is not an exclusive append
// lock and does not authorize the caller's mutation by itself.
func (s *Store) BeginSidecarMutation(ctx context.Context, id, ext string) (relativePath string, finish func(), err error) {
	if ctx == nil {
		return "", nil, errors.New("sidecar mutation requires a context")
	}
	if err := knownSidecar(ext); err != nil {
		return "", nil, err
	}
	if _, err := path(id); err != nil {
		return "", nil, err
	}
	if err := ctx.Err(); err != nil {
		return "", nil, err
	}
	finishUse, err := s.beginUse()
	if err != nil {
		return "", nil, err
	}
	s.mu.Lock()
	if err = s.authorizeIDMutationLocked(id); err != nil {
		s.mu.Unlock()
		finishUse()
		return "", nil, err
	}
	if err = ctx.Err(); err != nil {
		s.mu.Unlock()
		finishUse()
		return "", nil, err
	}
	if err = s.refuseUncertainLocked(id); err != nil {
		s.mu.Unlock()
		finishUse()
		return "", nil, err
	}
	if s.activeSidecars == nil {
		s.activeSidecars = make(map[string]int)
	}
	// The in-flight marker is installed before owner admission can wait, so a
	// concurrent finalization cannot pass between registration and this mark.
	s.noteFinalizationMutationLocked(id)
	s.noteSidecarLocked(id, ext)
	s.activeSidecars[id]++
	s.mu.Unlock()
	var ownerDone func()
	var once sync.Once
	cleanup := func() {
		once.Do(func() {
			s.mu.Lock()
			s.noteFinalizationMutationLocked(id)
			s.noteSidecarLocked(id, ext) // the file may have been created while mu was released
			s.activeSidecars[id]--
			if s.activeSidecars[id] == 0 {
				delete(s.activeSidecars, id)
			}
			s.mu.Unlock()
			if ownerDone != nil {
				ownerDone()
			}
			finishUse()
		})
	}
	admitted := false
	defer func() {
		if !admitted {
			cleanup()
		}
	}()
	ownerDone, err = s.BeginOwnerOperation(ctx, id)
	if err != nil {
		return "", nil, err
	}
	s.mu.Lock()
	if err = ctx.Err(); err == nil {
		err = s.refuseUncertainLocked(id)
	}
	if err == nil {
		relativePath, err = s.sidecarPathLocked(id, ext)
	}
	if err == nil {
		err = ctx.Err()
	}
	s.mu.Unlock()
	if err != nil {
		return "", nil, err
	}
	admitted = true
	return relativePath, cleanup, nil
}
