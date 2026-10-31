// Package joblifecycle is the one place a job is archived, unarchived or
// deleted. jobfiles moves the files; this package then makes every in-process
// copy of that job's state agree, by asking the owner of the job's declared
// kind to drop or pick the job back up. Every action is an operator or agent
// action; nothing archives or deletes a job on its own.
package joblifecycle

import (
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

// Syncer is a kind owner's in-process copy of its jobs.
type Syncer interface {
	// JobDropped forgets a job that left the active view (archived or deleted).
	JobDropped(id string)
	// JobRestored picks an unarchived job back up.
	JobRestored(job jobfiles.Job) error
}

// Uncached is the Syncer of a kind that keeps no in-process copy and reads the
// jobs home each time (goals).
type Uncached struct{}

func (Uncached) JobDropped(string)              {}
func (Uncached) JobRestored(jobfiles.Job) error { return nil }

// ArchivedJob is one row of the Archived view.
type ArchivedJob struct {
	ID                  string    `json:"id"`
	Kind                string    `json:"kind"`
	Title               string    `json:"title"`
	State               string    `json:"state"`
	Cause               string    `json:"cause"`
	CreatedAt           time.Time `json:"created_at"`
	UpdatedAt           time.Time `json:"updated_at"`
	OwnerConversationID string    `json:"owner_conversation_id"`
}

// Service serializes lifecycle actions and fans each out to the kind owner.
type Service struct {
	jobs *jobfiles.Store
	log  *slog.Logger

	mu      sync.Mutex
	syncers map[string]Syncer
}

func New(jobs *jobfiles.Store, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{jobs: jobs, log: log, syncers: map[string]Syncer{}}
}

// Register binds the owner of a job kind. A kind registers once.
func (s *Service) Register(kind string, sy Syncer) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, dup := s.syncers[kind]; dup {
		return fmt.Errorf("joblifecycle: kind %q already has an owner", kind)
	}
	s.syncers[kind] = sy
	return nil
}

func (s *Service) syncer(job jobfiles.Job) (Syncer, error) {
	sy, ok := s.syncers[job.Kind]
	if !ok {
		return nil, fmt.Errorf("job %s is a %q job and Gormlin has no owner for that kind", job.ID, job.Kind)
	}
	return sy, nil
}

// find returns the job and whether it is in the archive.
func (s *Service) find(id string) (jobfiles.Job, bool, error) {
	job, err := s.jobs.Read(id)
	if err == nil {
		return job, false, nil
	}
	if !jobfiles.IsMissing(err) {
		return jobfiles.Job{}, false, err
	}
	archived, lerr := s.jobs.ListArchived("")
	if lerr != nil {
		return jobfiles.Job{}, false, lerr
	}
	for _, a := range archived {
		if a.ID == id {
			return a, true, nil
		}
	}
	return jobfiles.Job{}, false, fmt.Errorf("job %s does not exist", id)
}

// Archive moves an active job out of the active view.
func (s *Service) Archive(id, by string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	job, archived, err := s.find(id)
	if err != nil {
		return s.fail("archive", id, by, err)
	}
	if archived {
		return s.fail("archive", id, by, fmt.Errorf("job %s is already archived", id))
	}
	sy, err := s.syncer(job)
	if err != nil {
		return s.fail("archive", id, by, err)
	}
	if err := s.jobs.Archive(id); err != nil {
		return s.fail("archive", id, by, err)
	}
	sy.JobDropped(id)
	s.done("archive", job, by)
	return nil
}

// Unarchive returns an archived job to the active view.
func (s *Service) Unarchive(id, by string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	job, archived, err := s.find(id)
	if err != nil {
		return s.fail("unarchive", id, by, err)
	}
	if !archived {
		return s.fail("unarchive", id, by, fmt.Errorf("job %s is not archived", id))
	}
	sy, err := s.syncer(job)
	if err != nil {
		return s.fail("unarchive", id, by, err)
	}
	if err := s.jobs.Unarchive(id); err != nil {
		return s.fail("unarchive", id, by, err)
	}
	if err := sy.JobRestored(job); err != nil {
		return s.fail("unarchive", id, by, fmt.Errorf("job %s is back in the active folder but its %s owner could not load it: %w", id, job.Kind, err))
	}
	s.done("unarchive", job, by)
	return nil
}

// Delete removes a job and its log, active or archived.
func (s *Service) Delete(id, by string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	job, _, err := s.find(id)
	if err != nil {
		return s.fail("delete", id, by, err)
	}
	sy, err := s.syncer(job)
	if err != nil {
		return s.fail("delete", id, by, err)
	}
	if err := s.jobs.Delete(id, by); err != nil {
		return s.fail("delete", id, by, err)
	}
	sy.JobDropped(id)
	s.done("delete", job, by)
	return nil
}

// MaxArchivedShown bounds one Archived view read; Total says how many exist.
const MaxArchivedShown = 500

// ArchivedPage is the Archived view: the newest archived jobs and the total.
type ArchivedPage struct {
	Jobs  []ArchivedJob `json:"jobs"`
	Total int           `json:"total"`
}

// ListArchived reads jobs/archive/ on demand, newest first, at most
// MaxArchivedShown rows.
func (s *Service) ListArchived() (ArchivedPage, error) {
	jobs, err := s.jobs.ListArchived("")
	if err != nil {
		return ArchivedPage{}, err
	}
	out := make([]ArchivedJob, 0, min(len(jobs), MaxArchivedShown))
	for i := len(jobs) - 1; i >= 0 && len(out) < MaxArchivedShown; i-- {
		j := jobs[i]
		out = append(out, ArchivedJob{ID: j.ID, Kind: j.Kind, Title: j.Title, State: j.State, Cause: j.Cause,
			CreatedAt: j.CreatedAt, UpdatedAt: j.UpdatedAt, OwnerConversationID: j.Owner.ConversationID})
	}
	return ArchivedPage{Jobs: out, Total: len(jobs)}, nil
}

func (s *Service) done(action string, job jobfiles.Job, by string) {
	s.log.Info("job lifecycle action", "module", "jobs", "receipt", true, "action", action, "job_id", job.ID, "kind", job.Kind, "title", job.Title, "by", by)
}

func (s *Service) fail(action, id, by string, err error) error {
	// The refusal is returned to the caller, who shows it; it is not a host fault, so it does not count as a warning.
	s.log.Info("job lifecycle action refused", "module", "jobs", "receipt", true, "action", action, "job_id", id, "by", by, "cause", err.Error())
	return err
}
