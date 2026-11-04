// Package jobfiles is the jobs home of docs/storage-four-homes-2026-10-27.md:
// one file per job, jobs/<id>.json, whatever kind of job it is (a command
// job, a DAG run, a goal, a child agent's assignment). Each kind owns its
// Body; this package owns only the envelope every job shares, so the Board,
// alerts and startup can list jobs of every kind the same way.
package jobfiles

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

// Folder holds every job file under the data root.
const Folder = "jobs"

// States a job can be in. A job that was running when Gormlin stopped is
// marked interrupted at the next start (MarkInterrupted).
const (
	StateRunning     = "running"
	StateHeld        = "held"
	StateDone        = "done"
	StateFailed      = "failed"
	StateCancelled   = "cancelled"
	StateInterrupted = "interrupted"
)

// Owner is the conversation and agent a job reports back to.
type Owner struct {
	ConversationID  string `json:"conversation_id,omitempty"`
	StandingAgentID string `json:"standing_agent_id,omitempty"`
}

// Job is the envelope of one job file. Body is the kind's own JSON.
type Job struct {
	ID        string          `json:"id"`
	Kind      string          `json:"kind"` // "command", "dag", "goal", "child"
	Title     string          `json:"title,omitempty"`
	State     string          `json:"state"`
	Cause     string          `json:"cause,omitempty"` // why it failed, was held or was interrupted
	Owner     Owner           `json:"owner"`
	CreatedAt time.Time       `json:"created_at"`
	UpdatedAt time.Time       `json:"updated_at"`
	Body      json.RawMessage `json:"body,omitempty"`
}

var validID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

// Store reads and writes job files. Each job has one writing owner (the
// package of its kind), which serializes its own writes. Listing reads an
// in-process index of the active folder, built on first use and updated by
// every write, archive and delete, so a Board refresh never re-reads files.
type Store struct {
	files  *filestore.Store
	log    *slog.Logger
	mu     sync.Mutex
	active map[string]Job // nil until loaded
	sink   stateSinkRef
}

func New(files *filestore.Store, log *slog.Logger) *Store {
	if log == nil {
		log = slog.Default()
	}
	return &Store{files: files, log: log}
}

func path(id string) (string, error) {
	if !validID.MatchString(id) {
		return "", fmt.Errorf("job id %q is not a valid file name", id)
	}
	return Folder + "/" + id + ".json", nil
}

// Write replaces the job's file with job, stamping UpdatedAt.
func (s *Store) Write(job Job) error {
	rel, err := path(job.ID)
	if err != nil {
		return err
	}
	if job.Kind == "" || job.State == "" {
		return fmt.Errorf("job %s needs a kind and a state", job.ID)
	}
	now := time.Now().UTC()
	if job.CreatedAt.IsZero() {
		job.CreatedAt = now
	}
	job.UpdatedAt = now
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.files.WriteJSON(rel, job); err != nil {
		return err
	}
	if s.active != nil {
		s.active[job.ID] = job
	}
	s.log.Info("job file written", "module", "jobs", "job_id", job.ID, "kind", job.Kind, "state", job.State, "cause", job.Cause)
	s.changed(job.Kind)
	return nil
}

// Read returns one job; a missing job satisfies errors.Is(err, os.ErrNotExist).
func (s *Store) Read(id string) (Job, error) {
	rel, err := path(id)
	if err != nil {
		return Job{}, err
	}
	var job Job
	err = s.files.ReadJSON(rel, &job)
	return job, err
}

// List returns every active job of kind ("" for all kinds), oldest first.
func (s *Store) List(kind string) ([]Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active == nil {
		jobs, err := s.readFolder(Folder, "")
		if err != nil {
			return nil, err
		}
		s.active = make(map[string]Job, len(jobs))
		for _, job := range jobs {
			s.active[job.ID] = job
		}
	}
	jobs := make([]Job, 0, len(s.active))
	for _, job := range s.active {
		if kind == "" || job.Kind == kind {
			jobs = append(jobs, job)
		}
	}
	sortJobs(jobs)
	return jobs, nil
}

// readFolder reads every job file in folder. A file that cannot be read is
// logged and skipped, never a reason to hide the rest.
func (s *Store) readFolder(folder, kind string) ([]Job, error) {
	names, err := s.files.List(folder, ".json")
	if err != nil {
		return nil, err
	}
	jobs := make([]Job, 0, len(names))
	for _, name := range names {
		var job Job
		if err := s.files.ReadJSON(folder+"/"+name, &job); err != nil {
			s.log.Error("job file unreadable", "module", "jobs", "file", folder+"/"+name, "error", err.Error(), "effect", "job skipped; it will not appear in Jobs")
			continue
		}
		if kind == "" || job.Kind == kind {
			jobs = append(jobs, job)
		}
	}
	sortJobs(jobs)
	return jobs, nil
}

func sortJobs(jobs []Job) {
	sort.Slice(jobs, func(a, b int) bool {
		if !jobs[a].CreatedAt.Equal(jobs[b].CreatedAt) {
			return jobs[a].CreatedAt.Before(jobs[b].CreatedAt)
		}
		return jobs[a].ID < jobs[b].ID
	})
}

// MarkInterrupted runs once at startup: a job still marked running or held
// has no live worker, so it becomes interrupted with the cause stated. Kinds
// whose envelope is a view of their own record (command, goal, dag) are skipped.
func (s *Store) MarkInterrupted() (int, error) {
	jobs, err := s.List("")
	if err != nil {
		return 0, err
	}
	n := 0
	for _, job := range jobs {
		// A command job's envelope state is derived from its record by the
		// jobs store and its recovery pass settles it; a goal's is derived from
		// the goal body, which goals.MarkInterruptedAtBoot settles (a paused
		// goal stays paused). A DAG run's is written from its run doc, which
		// stays the authority for held and running runs (the DAG store settles
		// them and matches the envelope on load). None is rewritten here.
		if job.Kind == "command" || job.Kind == "goal" || job.Kind == "dag" || (job.State != StateRunning && job.State != StateHeld) {
			continue
		}
		job.Cause = strings.TrimSpace("Gormlin stopped while this job was " + job.State + ". " + job.Cause)
		job.State = StateInterrupted
		if err := s.Write(job); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// IsMissing reports whether err means the job file does not exist.
func IsMissing(err error) bool { return errors.Is(err, os.ErrNotExist) }
