package jobfiles

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var (
	ErrRestoreStampWrite   = errors.New("cannot record the job's restore time")
	ErrRestoreStampInvalid = errors.New("the job's restore stamp is invalid")
)

func restoreStampRel(id string) string { return Folder + "/" + id + ".restored" }

// Fully write and sync the timestamp before replacing the previous attempt's stamp.
func (s *Store) writeRestoreStampLocked(id string) error {
	rel := restoreStampRel(id)
	path, err := s.files.Path(rel)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+id+".restored.*.tmp")
	if err != nil {
		return err
	}
	_, err = tmp.WriteString(s.nowLocked().Format(time.RFC3339Nano) + "\n")
	if err == nil {
		err = tmp.Sync()
	}
	err = errors.Join(err, tmp.Close())
	if err == nil {
		err = s.files.Move(Folder+"/"+filepath.Base(tmp.Name()), rel)
	}
	if err != nil {
		return errors.Join(err, os.Remove(tmp.Name()))
	}
	return nil
}

// RestoredAt reads the active-home stamp without acquiring a placement lease.
func (s *Store) RestoredAt(id string) (time.Time, bool, error) {
	finish, err := s.beginUse()
	if err != nil {
		return time.Time{}, false, err
	}
	defer finish()
	if _, err := path(id); err != nil {
		return time.Time{}, false, err
	}
	abs, err := s.files.Path(restoreStampRel(id))
	if err != nil {
		return time.Time{}, false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := os.Open(abs)
	if errors.Is(err, os.ErrNotExist) {
		return time.Time{}, false, nil
	}
	if err == nil {
		var data []byte
		data, err = io.ReadAll(io.LimitReader(f, 65))
		err = errors.Join(err, f.Close())
		if err == nil {
			if len(data) <= 64 {
				if at, parseErr := time.Parse(time.RFC3339Nano, strings.TrimSpace(string(data))); parseErr == nil {
					return at, true, nil
				}
			}
			err = fmt.Errorf("%w: expected RFC3339 time in %s", ErrRestoreStampInvalid, restoreStampRel(id))
		}
	}
	s.log.Warn("job restore stamp could not be read", "module", "jobs", "job_id", id, "cause", err.Error(), "effect", "job protected from the storage sweep")
	return time.Time{}, false, err
}

func (s *Store) removeRestoreStampLocked(id, action string) {
	if err := s.files.Remove(restoreStampRel(id)); err != nil {
		s.log.Warn("job restore stamp was not removed", "module", "jobs", "job_id", id, "action", action, "cause", err.Error(), "effect", "restore stamp left in jobs")
	}
}
