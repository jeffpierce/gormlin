package jobfiles

import (
	"fmt"
	"os"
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
)

// Sidecars is every sidecar extension a job can carry.
var Sidecars = []string{LogExt, ReviewExt}

func knownSidecar(ext string) error {
	for _, known := range Sidecars {
		if ext == known {
			return nil
		}
	}
	return fmt.Errorf("job sidecar %q is not a declared extension", ext)
}

// ListSidecars returns the ids of jobs that have a sidecar of ext in the
// active folder, sorted by name. Archived sidecars are not listed.
func (s *Store) ListSidecars(ext string) ([]string, error) {
	if err := knownSidecar(ext); err != nil {
		return nil, err
	}
	names, err := s.files.List(Folder, ext)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(names))
	for _, name := range names {
		ids = append(ids, strings.TrimSuffix(name, ext))
	}
	return ids, nil
}

// ReadSidecar decodes a job's sidecar into v, from the active folder or, when
// the job is archived, from jobs/archive/. A missing sidecar satisfies
// errors.Is(err, os.ErrNotExist).
func (s *Store) ReadSidecar(id, ext string, v any) error {
	if err := knownSidecar(ext); err != nil {
		return err
	}
	if _, err := path(id); err != nil {
		return err
	}
	err := s.files.ReadJSON(Folder+"/"+id+ext, v)
	if IsMissing(err) {
		err = s.files.ReadJSON(ArchiveFolder+"/"+id+ext, v)
	}
	return err
}

// WriteSidecar replaces a job's sidecar with v, in the folder the job's file
// lives in: active, or jobs/archive/ once archived. A job with no job file has
// no folder to keep the sidecar beside, so the write is refused. Holding mu
// keeps the folder choice and the write together against Archive.
func (s *Store) WriteSidecar(id, ext string, v any) error {
	if err := knownSidecar(ext); err != nil {
		return err
	}
	if _, err := path(id); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	folder, err := s.jobFolderLocked(id)
	if err != nil {
		return err
	}
	return s.files.WriteJSON(folder+"/"+id+ext, v)
}

// jobFolderLocked names the folder holding jobs/<id>.json. The caller holds mu.
func (s *Store) jobFolderLocked(id string) (string, error) {
	for _, folder := range []string{Folder, ArchiveFolder} {
		abs, err := s.files.Path(folder + "/" + id + ".json")
		if err != nil {
			return "", err
		}
		_, err = os.Stat(abs)
		if err == nil {
			return folder, nil
		}
		if !IsMissing(err) {
			return "", fmt.Errorf("stat job %s: %w", id, err)
		}
	}
	return "", fmt.Errorf("job %s has no job file to keep its sidecar beside", id)
}
