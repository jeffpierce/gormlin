package jobfiles

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

// ReadActiveExact reads one active envelope without the Jobs index or placement
// mutex. It observes a whole version across atomic replacement. Placement may
// change after the read. A writer must compare the exact envelope at commit.
func (s *Store) ReadActiveExact(id string) (Job, error) {
	finish, err := s.beginUse()
	if err != nil {
		return Job{}, err
	}
	defer finish()
	rel, err := path(id)
	if err != nil {
		return Job{}, err
	}
	name, err := s.files.Path(rel)
	if err != nil {
		return Job{}, err
	}
	file, err := openExactEnvelope(name)
	if err != nil {
		return Job{}, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, filestore.MaxFileBytes+1))
	if err != nil {
		return Job{}, fmt.Errorf("read %s: %w", rel, err)
	}
	if len(data) > filestore.MaxFileBytes {
		return Job{}, fmt.Errorf("%s exceeds the retained envelope size bound", rel)
	}
	var job Job
	if err := json.Unmarshal(data, &job); err != nil {
		return Job{}, fmt.Errorf("decode %s: %w", rel, err)
	}
	if job.ID != id || job.Kind == "" || job.State == "" {
		return Job{}, fmt.Errorf("job %s has an invalid envelope", id)
	}
	return job, nil
}
