package jobfiles

import (
	"fmt"
	"os"
	"reflect"
)

// ArchiveFolder holds archived jobs: out of the active view, kept on disk,
// read on demand by the Archived view.
const ArchiveFolder = Folder + "/archive"

// LogPath is the data-root-relative output log of a job, wherever it lives.
func (s *Store) LogPath(id string) (string, error) {
	finish, err := s.beginUse()
	if err != nil {
		return "", err
	}
	defer finish()
	if _, err := path(id); err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sidecarPathLocked(id, LogExt)
}

// refuseLive names why a running or held job cannot leave the active view:
// it still has a worker, which must be stopped first.
func refuseLive(job Job, action string) error {
	if job.State == StateRunning || job.State == StateHeld {
		return fmt.Errorf("job %s is still %s; stop it before it can be %s", job.ID, job.State, action)
	}
	return nil
}

// Archive moves the job's file and every sidecar into jobs/archive/.
func (s *Store) Archive(id string) error { return s.place(id, true) }

// Unarchive is also a retry: reconcile both homes even if the envelope moved.
func (s *Store) Unarchive(id string) error { return s.place(id, false) }

func (s *Store) place(id string, archive bool) error {
	lease, err := s.BeginPlacement(id)
	if err != nil {
		return err
	}
	var notify func()
	defer func() {
		lease.Release()
		if notify != nil {
			notify()
		}
	}()
	notify, err = lease.Move(archive)
	return err
}

func (s *Store) placeDeferred(id, to string) (notify func(), result error) {
	finish, err := s.beginUse()
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	changed, kind := false, ""
	completed := false
	defer func() {
		if changed {
			s.indexAfterMoveLocked(id, to, completed)
			s.noteSidecarsLocked(id)
			s.inventoryVersion++
			s.archiveRevision++
		}
		s.mu.Unlock()
		if changed {
			notify = func() {
				defer finish()
				s.changed(kind)
				if completed {
					s.log.Info("job placement completed", "module", "jobs", "job_id", id, "kind", kind, "folder", to)
				}
			}
		} else {
			finish()
		}
	}()
	job, from, err := s.readRetainedLocked(id)
	if err != nil {
		return nil, err
	}
	if err := s.authorizeKindMutationLocked(job.Kind, id, nil); err != nil {
		return nil, err
	}
	if err := refuseLive(job, "moved"); err != nil {
		return nil, err
	}
	// Partial progress is visible even on failure; invalidate every affected view.
	changed, kind = true, job.Kind
	s.noteFinalizationMutationLocked(id)
	s.noteRetainedChangeLocked(id)
	for _, ext := range Sidecars {
		home, err := s.uniqueLocked(id, ext)
		if err != nil {
			return nil, err
		}
		if home != "" && home != to {
			if err := s.files.Move(home+"/"+id+ext, to+"/"+id+ext); err != nil {
				return nil, fmt.Errorf("move job %s %s (retry to finish): %w", id, ext, err)
			}
		}
	}
	// The envelope is the final placement anchor, never an intent ledger.
	if from != to {
		if err := s.files.Move(from+"/"+id+".json", to+"/"+id+".json"); err != nil {
			return nil, fmt.Errorf("move job %s envelope (sidecars preserved; retry): %w", id, err)
		}
	}
	completed = true
	return nil, nil
}

// Delete removes sidecars first from both homes, then the envelope. The
// retained envelope makes any partial deletion discoverable and retryable.
func (s *Store) Delete(id, by string) error { return s.deleteRetained(id, by, nil) }

// DeleteIfUnchanged removes the exact envelope verified by the kind owner.
// The comparison and removal share the placement lock with every job write.
func (s *Store) DeleteIfUnchanged(expected Job, by string) error {
	return s.deleteRetained(expected.ID, by, &expected)
}

func (s *Store) deleteRetained(id, by string, expected *Job) error {
	lease, err := s.BeginPlacement(id)
	if err != nil {
		return err
	}
	var notify func()
	defer func() {
		lease.Release()
		if notify != nil {
			notify()
		}
	}()
	s.ownerMu.Lock()
	unsettled := s.placementUnsettled[id]
	s.ownerMu.Unlock()
	if unsettled {
		return fmt.Errorf("job %s placement needs owner reconciliation; retry the placement first", id)
	}
	err = s.deleteRetainedSlot(id, by, expected, &notify)
	return err
}

// deleteRetainedDeferred returns the invalidation to its caller so an outer
// identity fence can release its lock before invoking the state sink.
func (s *Store) deleteRetainedDeferred(id, by string, expected *Job) (notify func(), result error) {
	result = s.deleteRetainedSlot(id, by, expected, &notify)
	return notify, result
}

// deleteRetainedSlot publishes the notification into the caller's own slot
// before I/O, so the direct Delete wrapper can flush it during panic unwind.
func (s *Store) deleteRetainedSlot(id, by string, expected *Job, notify *func()) (result error) {
	finish, err := s.beginUse()
	if err != nil {
		return err
	}
	s.mu.Lock()
	changed, kind := false, ""
	completed, title := false, ""
	defer func() {
		if changed {
			if completed {
				s.indexRemoveLocked(id)
			} else {
				s.dropIndexLocked("job delete partially completed")
			}
			s.noteSidecarsLocked(id)
			s.inventoryVersion++
			s.archiveRevision++
		}
		s.mu.Unlock()
		if !changed {
			finish()
		}
	}()
	job, folder, err := s.readRetainedLocked(id)
	if err != nil {
		return err
	}
	if err := s.authorizeKindMutationLocked(job.Kind, id, nil); err != nil {
		return err
	}
	if expected != nil && !reflect.DeepEqual(job, *expected) {
		return fmt.Errorf("job %s changed while its retained result was checked; retry deletion", id)
	}
	if err := refuseLive(job, "deleted"); err != nil {
		return err
	}
	if err := refuseRetainedResources(job); err != nil {
		return err
	}
	if err := s.refuseOutputChargeDeletionLocked(job); err != nil {
		return err
	}
	if err := s.refuseUnsettledDAGReplayLocked(job); err != nil {
		return err
	}
	changed, kind = true, job.Kind
	title = job.Title
	*notify = func() {
		defer finish()
		s.changed(kind)
		if completed {
			s.log.Info("job deleted", "module", "jobs", "job_id", id, "kind", kind, "title", title, "by", by)
		}
	}
	s.noteFinalizationMutationLocked(id)
	s.noteRetainedChangeLocked(id)
	for _, ext := range Sidecars {
		for _, home := range []string{Folder, ArchiveFolder} {
			rel := home + "/" + id + ext
			var err error
			if ext == CommandActionsExt {
				var abs string
				abs, err = s.files.Path(rel)
				if err == nil {
					err = os.RemoveAll(abs)
				}
			} else {
				err = s.files.Remove(rel)
			}
			if err != nil {
				return fmt.Errorf("delete job %s %s partially completed; envelope kept for retry: %w", id, ext, err)
			}
		}
	}
	if err := s.files.Remove(folder + "/" + id + ".json"); err != nil {
		return fmt.Errorf("delete job %s envelope (sidecars removed; retry): %w", id, err)
	}
	if s.retired == nil {
		s.retired = make(map[string]struct{})
	}
	s.retired[id] = struct{}{}
	completed = true
	return nil
}

// ListArchived reads jobs/archive/ on demand ("" for all kinds).
func (s *Store) ListArchived(kind string) ([]Job, error) {
	finish, err := s.beginUse()
	if err != nil {
		return nil, err
	}
	defer finish()
	s.mu.Lock()
	for _, attempt := range s.uncertainWrites {
		if attempt.home == ArchiveFolder && (kind == "" || attempt.job.Kind == kind) {
			s.mu.Unlock()
			return nil, ErrWriteUnconfirmed
		}
	}
	jobs, failures, err := s.readFolderLocked(ArchiveFolder, kind)
	if kind == "" {
		visible := jobs[:0]
		for _, job := range jobs {
			if job.Kind != DAGReplayKind {
				visible = append(visible, job)
			}
		}
		jobs = visible
	}
	s.mu.Unlock()
	s.logReadFailures(failures)
	return jobs, err
}
