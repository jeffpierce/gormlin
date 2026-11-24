package jobfiles

import (
	"encoding/json"
	"fmt"
	"os"
)

// ReadRetainedKind is ReadRetained for a caller that wants the body of one kind only. A job of another kind that
// is larger than the header read (headerRead) comes back with its envelope fields and no Body, read from the
// first few KB of its file however large the body is; hasBody says which. A file larger than that whose first
// bytes are not a job's envelope header is refused with ErrHeaderUnrecognized, never read whole.
// A job of the kind asked for, or any
// small file, is read whole. The archived flag is the home the file was found in.
func (s *Store) ReadRetainedKind(id, kind string) (job Job, archived, hasBody bool, err error) {
	finish, err := s.beginUse()
	if err != nil {
		return Job{}, false, false, err
	}
	defer finish()
	if _, err := path(id); err != nil {
		return Job{}, false, false, err
	}
	s.mu.Lock()
	folder, err := s.jobFolderLocked(id)
	if err != nil {
		s.mu.Unlock()
		return Job{}, false, false, err
	}
	raw := s.readRawEnvelopeLocked(folder, id, false, kind, true)
	s.mu.Unlock()
	switch {
	case raw.gone:
		return Job{}, false, false, fmt.Errorf("job %s: %w", id, os.ErrNotExist)
	case raw.err != nil:
		return Job{}, false, false, raw.err
	case raw.headerOnly:
		return raw.header, folder == ArchiveFolder, false, nil
	}
	if err := json.Unmarshal(raw.data, &job); err != nil {
		return Job{}, false, false, fmt.Errorf("decode %s/%s.json: %w", folder, id, err)
	}
	if job.ID != id || job.Kind == "" || job.State == "" {
		return Job{}, false, false, fmt.Errorf("job %s has an invalid envelope", id)
	}
	return job, folder == ArchiveFolder, true, nil
}
