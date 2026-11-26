package jobfiles

import (
	"errors"
	"fmt"
)

// ErrRetainedEnvelopeMissing means the exact lookup checked every home.
var ErrRetainedEnvelopeMissing = errors.New("retained job envelope is missing")

// ReadRetainedKindExact reads the exact envelope across a known kind's active,
// flat archive, and monthly archive folders. Enumerate month names even when the
// cached index has no entry, so an unreadable folder cannot look like absence.
func (s *Store) ReadRetainedKindExact(kind, id string) (Job, bool, error) {
	finish, err := s.beginUse()
	if err != nil {
		return Job{}, false, err
	}
	defer finish()
	if _, err := path(id); err != nil {
		return Job{}, false, err
	}
	defer s.lockFor("exact retained kind read")()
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
			return Job{}, false, fmt.Errorf("job %s has conflicting envelope copies; both preserved", id)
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
