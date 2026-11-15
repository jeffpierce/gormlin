package jobfiles

import (
	"fmt"
	"os"
)

// The selected owner lease prevents placement changes while the original pin
// detects all mediated same-ID writes, including ABA. The caller revalidates
// both after this unlocked read, before returning the unpublished baseline.
func (s *Store) readSelectedRetained(id string) (Job, bool, error) {
	home, err := s.uniqueLocked(id, ".json")
	if err != nil {
		return Job{}, false, err
	}
	if home == "" {
		return Job{}, false, fmt.Errorf("job %s has no retained envelope: %w", id, os.ErrNotExist)
	}
	var job Job
	if err = s.files.ReadJSON(home+"/"+id+".json", &job); err != nil {
		return Job{}, false, err
	}
	if job.ID != id || job.Kind == "" || job.State == "" {
		return Job{}, false, fmt.Errorf("job %s has an invalid envelope", id)
	}
	return job, home == ArchiveFolder, nil
}
