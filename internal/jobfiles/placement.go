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

// readRetainedLocked reads id's envelope from whichever folder holds it, looking in hint's folders first ("" when
// the caller does not know the kind). It returns the folder it was read from.
func (s *Store) readRetainedLocked(id, hint string) (Job, string, error) {
	if _, err := path(id); err != nil {
		return Job{}, "", err
	}
	folder, err := s.jobFolderLocked(id, hint)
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
// jobs-home mutex. A replace of the envelope no longer needs that (filestore replaceRetry waits out a reader's open
// handle for up to 200 ms), but a move still does: archive, unarchive and delete rename or remove the envelope with
// the mutex held and do not retry (filestore Move is one os.Rename), and ReadJSON opens the file with os.Open, which
// on Windows does not share delete, so a read outside the mutex could fail a concurrent move of this job. An
// envelope is small; the hold is logged (lockFor).
func (s *Store) ReadRetained(id string) (Job, bool, error) {
	finish, err := s.beginUse()
	if err != nil {
		return Job{}, false, err
	}
	defer finish()
	defer s.lockFor("retained read")()
	job, folder, err := s.readRetainedLocked(id, s.kindHintLocked(id))
	return job, homeArchived(folder), err
}

// readRetainedHinted is ReadRetained for a caller that listed id in kind's folder (it looks there first).
func (s *Store) readRetainedHinted(id, kind string) (Job, bool, error) {
	defer s.lockFor("retained read")()
	job, folder, err := s.readRetainedLocked(id, kind)
	return job, homeArchived(folder), err
}

// sidecarPathLocked is where id's sidecar of ext is: beside the envelope, or in the kind's other folder when a
// move left it there.
func (s *Store) sidecarPathLocked(id, ext string) (string, error) {
	home, err := s.jobFolderLocked(id, s.kindHintLocked(id))
	if err != nil {
		return "", err
	}
	placed, err := s.uniqueInKind(id, ext, homeKind(home))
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
	if homeArchived(to) {
		s.indexRemoveLocked(id, kind)
		return
	}
	var job Job
	if err := s.files.ReadJSON(to+"/"+id+".json", &job); err != nil {
		if kind == TrackedDAGKind {
			s.dagSummaryUncertainLocked(id, "unarchived run could not be read")
		}
		s.dropIndexLocked("unarchived job could not be read: " + err.Error())
		return
	}
	s.indexPutLocked(job)
}
