package jobfiles

import (
	"fmt"
	"os"
)

// readPinnedPreimageOutsideRootLocked runs while this exact ID has an
// in-flight marker and placement owner. Mediated same-ID mutations are held;
// the root mutex is reacquired even on panic before caller cleanup runs.
func (s *Store) readPinnedPreimageOutsideRootLocked(id, kind string, read func(string, any) error) (job Job, home string, err error) {
	s.mu.Unlock()
	defer s.mu.Lock()
	home, err = s.uniqueLocked(id, ".json", kind)
	if err != nil {
		return Job{}, "", err
	}
	if home == "" {
		if err = s.rejectOrphanSidecarsLocked(id); err != nil {
			return Job{}, "", err
		}
		return Job{}, "", fmt.Errorf("job %s has no retained envelope: %w", id, os.ErrNotExist)
	}
	if err = read(home+"/"+id+".json", &job); err != nil {
		return Job{}, home, err
	}
	if job.ID != id || job.Kind == "" || job.State == "" {
		return Job{}, home, fmt.Errorf("job %s has an invalid envelope", id)
	}
	return job, home, nil
}
