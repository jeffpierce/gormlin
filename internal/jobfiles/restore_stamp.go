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

// restoreStampExt names jobs/<kind>/<id>.restored: when an archived job was last brought back.
const restoreStampExt = ".restored"

func restoreStampRel(kind, id string) string { return KindFolder(kind) + "/" + id + restoreStampExt }

// Fully write and sync the timestamp before replacing the previous attempt's stamp.
func (s *Store) writeRestoreStampLocked(kind, id string) error {
	rel := restoreStampRel(kind, id)
	path, err := s.files.Path(rel)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil { // every job of the kind may be archived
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
		err = s.files.Move(KindFolder(kind)+"/"+filepath.Base(tmp.Name()), rel)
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
	s.mu.Lock()
	defer s.mu.Unlock()
	home, err := s.uniqueLocked(id, ".json", s.kindHintLocked(id))
	if err != nil {
		return time.Time{}, false, err
	}
	if home == "" {
		return time.Time{}, false, nil // no job, no stamp of it
	}
	rel := restoreStampRel(homeKind(home), id)
	abs, err := s.files.Path(rel)
	if err != nil {
		return time.Time{}, false, err
	}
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
			err = fmt.Errorf("%w: expected RFC3339 time in %s", ErrRestoreStampInvalid, rel)
		}
	}
	s.log.Warn("job restore stamp could not be read", "module", "jobs", "job_id", id, "cause", err.Error(), "effect", "job protected from the storage sweep")
	return time.Time{}, false, err
}

func (s *Store) removeRestoreStampLocked(kind, id, action string) {
	if err := s.files.Remove(restoreStampRel(kind, id)); err != nil {
		s.log.Warn("job restore stamp was not removed", "module", "jobs", "job_id", id, "action", action, "cause", err.Error(), "effect", "restore stamp left in jobs")
	}
}
