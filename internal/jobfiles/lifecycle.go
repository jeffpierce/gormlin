package jobfiles

import (
	"errors"
	"fmt"
	"os"
)

// ArchiveFolder holds archived jobs: out of the active view, kept on disk,
// read on demand by the Archived view.
const ArchiveFolder = Folder + "/archive"

func archivedPath(id string) (string, error) {
	if !validID.MatchString(id) {
		return "", fmt.Errorf("job id %q is not a valid file name", id)
	}
	return ArchiveFolder + "/" + id + ".json", nil
}

// LogPath is the data-root-relative output log of a job, wherever it lives.
func (s *Store) LogPath(id string) (string, error) {
	if _, err := path(id); err != nil {
		return "", err
	}
	if _, err := s.readArchived(id); err == nil {
		return ArchiveFolder + "/" + id + LogExt, nil
	}
	return Folder + "/" + id + LogExt, nil
}

func (s *Store) readArchived(id string) (Job, error) {
	rel, err := archivedPath(id)
	if err != nil {
		return Job{}, err
	}
	var job Job
	err = s.files.ReadJSON(rel, &job)
	return job, err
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
func (s *Store) Archive(id string) error {
	job, err := s.Read(id)
	if err != nil {
		return err
	}
	if err := refuseLive(job, "archived"); err != nil {
		return err
	}
	if err := s.move(id, Folder, ArchiveFolder); err != nil {
		return err
	}
	s.log.Info("job archived", "module", "jobs", "job_id", id, "kind", job.Kind, "title", job.Title)
	return nil
}

// Unarchive moves an archived job back into the active view.
func (s *Store) Unarchive(id string) error {
	job, err := s.readArchived(id)
	if err != nil {
		return err
	}
	if err := s.move(id, ArchiveFolder, Folder); err != nil {
		return err
	}
	s.mu.Lock()
	if s.active != nil {
		s.active[id] = job
	}
	s.mu.Unlock()
	s.log.Info("job unarchived", "module", "jobs", "job_id", id, "kind", job.Kind, "title", job.Title)
	return nil
}

// move renames <from>/<id>.json and each sidecar that exists to the other
// folder. The job file moves first, so a failed move leaves no sidecar behind
// a job that is still active.
func (s *Store) move(id, from, to string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.files.Move(from+"/"+id+".json", to+"/"+id+".json"); err != nil {
		return fmt.Errorf("move job %s: %w", id, err)
	}
	for _, ext := range Sidecars {
		if err := s.files.Move(from+"/"+id+ext, to+"/"+id+ext); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("move job %s %s: %w", id, ext, err)
		}
	}
	if s.active != nil && from == Folder {
		delete(s.active, id)
	}
	s.changed("")
	return nil
}

// Delete removes a job's file and every sidecar, active or archived. It is
// always an operator or agent action (by names who); nothing deletes jobs on
// its own.
func (s *Store) Delete(id, by string) error {
	job, err := s.Read(id)
	folder := Folder
	if IsMissing(err) {
		job, err = s.readArchived(id)
		folder = ArchiveFolder
	}
	if err != nil {
		return err
	}
	if err := refuseLive(job, "deleted"); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.files.Remove(folder + "/" + id + ".json"); err != nil {
		return err
	}
	for _, ext := range Sidecars {
		if err := s.files.Remove(folder + "/" + id + ext); err != nil {
			return err
		}
	}
	if s.active != nil {
		delete(s.active, id)
	}
	s.log.Info("job deleted", "module", "jobs", "job_id", id, "kind", job.Kind, "title", job.Title, "by", by)
	s.changed(job.Kind)
	return nil
}

// ListArchived reads jobs/archive/ on demand ("" for all kinds).
func (s *Store) ListArchived(kind string) ([]Job, error) { return s.readFolder(ArchiveFolder, kind) }
