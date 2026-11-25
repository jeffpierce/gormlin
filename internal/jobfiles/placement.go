package jobfiles

import (
	"fmt"
	"os"
)

func (s *Store) exists(rel string) (bool, error) {
	abs, err := s.files.Path(rel)
	if err != nil {
		return false, err
	}
	_, err = os.Stat(abs)
	if IsMissing(err) {
		return false, nil
	}
	return err == nil, err
}

// uniqueLocked never chooses between two retained copies. Preserve both and
// require explicit repair rather than overwriting potentially different data.
func (s *Store) uniqueLocked(id, ext string) (string, error) {
	found := ""
	for _, folder := range []string{Folder, ArchiveFolder} {
		ok, err := s.exists(folder + "/" + id + ext)
		if err != nil {
			return "", err
		}
		if ok {
			if found != "" {
				return "", fmt.Errorf("job %s has conflicting %s copies in both homes; both preserved", id, ext)
			}
			found = folder
		}
	}
	return found, nil
}

func (s *Store) readRetainedLocked(id string) (Job, string, error) {
	if _, err := path(id); err != nil {
		return Job{}, "", err
	}
	folder, err := s.jobFolderLocked(id)
	if err != nil {
		return Job{}, "", err
	}
	var job Job
	err = s.files.ReadJSON(folder+"/"+id+".json", &job)
	if err == nil && (job.ID != id || job.Kind == "" || job.State == "") {
		err = fmt.Errorf("job %s has an invalid envelope", id)
	}
	return job, folder, err
}

// ReadRetained resolves one envelope across both homes without hiding corruption. It reads the file under the
// jobs-home mutex on purpose: on Windows a rename that replaces a file fails while any handle is open on it, even
// one that shares delete, so a read outside the mutex could fail a concurrent write of this job. Its hold is
// logged (lockFor).
func (s *Store) ReadRetained(id string) (Job, bool, error) {
	finish, err := s.beginUse()
	if err != nil {
		return Job{}, false, err
	}
	defer finish()
	defer s.lockFor("retained read")()
	job, folder, err := s.readRetainedLocked(id)
	return job, folder == ArchiveFolder, err
}

func (s *Store) sidecarPathLocked(id, ext string) (string, error) {
	home, err := s.jobFolderLocked(id)
	if err != nil {
		return "", err
	}
	placed, err := s.uniqueLocked(id, ext)
	if err != nil {
		return "", err
	}
	if placed != "" {
		home = placed
	}
	return home + "/" + id + ext, nil
}

// WithLogPath keeps placement stable through a bounded read. The callback must
// not call a kind owner or this Store: owner -> placement is the lock order.
func (s *Store) WithLogPath(id string, read func(string) error) error {
	finish, err := s.beginUse()
	if err != nil {
		return err
	}
	defer finish()
	if _, err := path(id); err != nil {
		return err
	}
	// The read runs under the mutex: the callback opens the log itself and need not share delete, so an archive
	// move renaming the log meanwhile could fail. Its hold is logged (lockFor).
	defer s.lockFor("output log read")()
	rel, err := s.sidecarPathLocked(id, LogExt)
	if err != nil {
		return err
	}
	return read(rel)
}

// indexAfterMoveLocked settles the index after an archive or unarchive of id.
func (s *Store) indexAfterMoveLocked(id, kind, to string, completed bool) {
	if !completed {
		if kind == TrackedDAGKind {
			s.dagSummaryUncertainLocked(id, "job move partially completed")
		}
		s.dropIndexLocked("job move partially completed")
		return
	}
	if to == ArchiveFolder {
		s.indexRemoveLocked(id, kind)
		return
	}
	var job Job
	if err := s.files.ReadJSON(Folder+"/"+id+".json", &job); err != nil {
		if kind == TrackedDAGKind {
			s.dagSummaryUncertainLocked(id, "unarchived run could not be read")
		}
		s.dropIndexLocked("unarchived job could not be read: " + err.Error())
		return
	}
	s.indexPutLocked(job)
}
