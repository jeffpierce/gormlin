package jobfiles

import (
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

// ReadActiveExact reads one active envelope without the Jobs index or placement mutex: it finds the kind folder
// holding id (a stat per kind folder until found) and reads the file whole, sharing delete, so a concurrent move
// is not refused and a replace is never seen half-done. On Windows a replace-rename of this file is refused while
// the read's handle is open; the writer retries it for a bounded time (filestore replaceRetry), so this read can
// delay a write of the same job but not fail it. Placement may change after the read. A writer must compare the
// exact envelope at commit.
func (s *Store) ReadActiveExact(id string) (Job, error) {
	finish, err := s.beginUse()
	if err != nil {
		return Job{}, err
	}
	defer finish()
	if _, err := path(id); err != nil {
		return Job{}, err
	}
	home, err := s.uniqueLocked(id, ".json", "")
	if err != nil {
		return Job{}, err
	}
	if home == "" || homeArchived(home) {
		return Job{}, &os.PathError{Op: "open", Path: id + ".json", Err: os.ErrNotExist}
	}
	return s.readActiveExactIn(home, id)
}

// readActiveExactIn is ReadActiveExact for a caller that knows the folder (one kind's active folder).
func (s *Store) readActiveExactIn(folder, id string) (Job, error) {
	rel := folder + "/" + id + ".json"
	name, err := s.files.Path(rel)
	if err != nil {
		return Job{}, err
	}
	file, err := openExactEnvelope(name)
	if err != nil {
		return Job{}, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, int64(filestore.FileBound())+1))
	if err != nil {
		return Job{}, fmt.Errorf("read %s: %w", rel, err)
	}
	if len(data) > filestore.FileBound() {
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
