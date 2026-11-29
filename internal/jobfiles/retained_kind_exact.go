package jobfiles

import (
	"errors"
	"fmt"
	"os"
)

// ErrRetainedEnvelopeMissing means the exact lookup checked every home.
var ErrRetainedEnvelopeMissing = errors.New("retained job envelope is missing")

// ReadRetainedKindExact reads the exact envelope across a known kind's active,
// flat archive, and monthly archive folders. Enumerate month names even when the
// cached index has no entry, so an unreadable folder cannot look like absence.
//
// It takes no jobs-home mutex (read_offlock.go): the folder listing and the stats need none, and the envelope is
// read through a handle that shares delete. A move is one rename, so a lookup that straddles one can find the
// envelope nowhere or find it and then fail the open; it looks again, readLooks times. Under the mutex, at boot, the
// DAG worker roster made ~140 of these in a row, each holding it 5-10 ms (up to 54 ms) while every other job read
// and write waited.
func (s *Store) ReadRetainedKindExact(kind, id string) (Job, bool, error) {
	finish, err := s.beginUse()
	if err != nil {
		return Job{}, false, err
	}
	defer finish()
	if _, err := path(id); err != nil {
		return Job{}, false, err
	}
	var job Job
	var archived bool
	for look := 1; look <= readLooks; look++ {
		job, archived, err = s.readRetainedKindExactOnce(kind, id)
		if !errors.Is(err, ErrRetainedEnvelopeMissing) && !errors.Is(err, os.ErrNotExist) && !errors.Is(err, errConflictingCopies) {
			break // found and read, or a failure no second look changes (an unreadable folder)
		}
	}
	if err == nil {
		s.noteKindHint(job)
	}
	return job, archived, err
}

func (s *Store) readRetainedKindExactOnce(kind, id string) (Job, bool, error) {
	archives, err := KindArchiveFolders(s.files.Root(), kind)
	if err != nil {
		return Job{}, false, fmt.Errorf("list %s archive folders: %w", kind, err)
	}
	var home string
	for _, folder := range append([]string{KindFolder(kind)}, archives...) {
		exists, err := s.exists(folder + "/" + id + ".json")
		if err != nil {
			return Job{}, false, err
		}
		if !exists {
			continue
		}
		if home != "" {
			return Job{}, false, fmt.Errorf("job %s has conflicting envelope copies; both preserved: %w", id, errConflictingCopies)
		}
		home = folder
	}
	if home == "" {
		return Job{}, false, ErrRetainedEnvelopeMissing
	}
	job, err := s.readActiveExactIn(home, id)
	if err == nil && job.Kind != kind {
		err = fmt.Errorf("job %s has kind %s in the %s folder", id, job.Kind, kind)
	}
	return job, homeArchived(home), err
}
