package jobfiles

import (
	"fmt"
	"os"
	"sort"
	"strings"
)

// Sidecar extensions: files that belong to a job beside jobs/<id>.json. They
// move, archive and delete with the job file, and a missing sidecar is not an
// error. Sidecars is the one declared list every lifecycle step follows.
const (
	// LogExt is the job's output log, jobs/<id>.log.
	LogExt = ".log"
	// ReviewExt holds a DAG run's review changesets, jobs/<run_id>.review.
	// It is deliberately not ".json": Store.List reads every jobs/*.json as a
	// job envelope, and a review file is not one.
	ReviewExt = ".review"
	// DAGLogExportsExt holds the append-only index of a run's published logs.
	DAGLogExportsExt = ".logexports"
	// CommandActionsExt keeps a command job's durable control history.
	CommandActionsExt = ".actions"
)

// Sidecars is every sidecar extension a job can carry.
var Sidecars = []string{LogExt, ReviewExt, DAGLogExportsExt, CommandActionsExt}

func knownSidecar(ext string) error {
	for _, known := range Sidecars {
		if ext == known {
			return nil
		}
	}
	return fmt.Errorf("job sidecar %q is not a declared extension", ext)
}

// ListSidecars returns active-envelope ids with a sidecar in either home,
// sorted by name. Sidecar placement alone never changes review membership.
func (s *Store) ListSidecars(ext string) ([]string, error) {
	finish, err := s.beginUse()
	if err != nil {
		return nil, err
	}
	defer finish()
	if err := knownSidecar(ext); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.uncertainWrites) != 0 {
		return nil, ErrWriteUnconfirmed
	}
	names, err := s.files.List(Folder, ".json")
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(names))
	for _, name := range names {
		id := strings.TrimSuffix(name, ".json")
		if _, err := s.jobFolderLocked(id); err != nil {
			return nil, err
		}
		home, err := s.uniqueLocked(id, ext)
		if err != nil {
			return nil, err
		}
		if home != "" {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids, nil
}

// ReadSidecar decodes a job's sidecar into v, from the active folder or, when
// the job is archived, from jobs/archive/. A missing sidecar satisfies
// errors.Is(err, os.ErrNotExist).
func (s *Store) ReadSidecar(id, ext string, v any) error {
	finish, err := s.beginUse()
	if err != nil {
		return err
	}
	defer finish()
	if err := knownSidecar(ext); err != nil {
		return err
	}
	if _, err := path(id); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.refuseUncertainLocked(id); err != nil {
		return err
	}
	rel, err := s.sidecarPathLocked(id, ext)
	if err != nil {
		return err
	}
	return s.files.ReadJSON(rel, v)
}

// WriteSidecar replaces a job's sidecar with v, in the folder the job's file
// lives in: active, or jobs/archive/ once archived. A job with no job file has
// no folder to keep the sidecar beside, so the write is refused. Holding mu
// keeps the folder choice and the write together against Archive.
func (s *Store) WriteSidecar(id, ext string, v any) error {
	finish, err := s.beginUse()
	if err != nil {
		return err
	}
	defer finish()
	if err := knownSidecar(ext); err != nil {
		return err
	}
	if _, err := path(id); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.authorizeIDMutationLocked(id); err != nil {
		return err
	}
	if err := s.refuseUncertainLocked(id); err != nil {
		return err
	}
	rel, err := s.sidecarPathLocked(id, ext)
	if err != nil {
		return err
	}
	s.noteFinalizationMutationLocked(id)
	return s.files.WriteJSON(rel, v)
}

// WithSidecarPath keeps a sidecar's placement stable throughout an owner
// operation. The callback must not call this Store or another kind owner.
func (s *Store) WithSidecarPath(id, ext string, use func(string) error) error {
	finish, err := s.beginUse()
	if err != nil {
		return err
	}
	defer finish()
	if err := knownSidecar(ext); err != nil {
		return err
	}
	if _, err := path(id); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.authorizeIDMutationLocked(id); err != nil {
		return err
	}
	if err := s.refuseUncertainLocked(id); err != nil {
		return err
	}
	rel, err := s.sidecarPathLocked(id, ext)
	if err != nil {
		return err
	}
	abs, err := s.files.Path(rel)
	if err != nil {
		return err
	}
	// This callback may write; conservatively invalidate before invoking it.
	s.noteFinalizationMutationLocked(id)
	return use(abs)
}

// jobFolderLocked names the folder holding jobs/<id>.json. The caller holds mu.
func (s *Store) jobFolderLocked(id string) (string, error) {
	folder, err := s.uniqueLocked(id, ".json")
	if err != nil {
		return "", err
	}
	if folder == "" {
		return "", fmt.Errorf("job %s has no envelope; sidecars preserved for explicit recovery: %w", id, os.ErrNotExist)
	}
	return folder, nil
}
