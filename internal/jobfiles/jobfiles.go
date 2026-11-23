// Package jobfiles is the jobs home of the data root:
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
	"runtime"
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
// in-process index of the active folder, built on first use (by parallel
// readers, off Store.mu: index_build.go) and updated by every write, archive
// and delete, so a Board refresh never re-reads files.
type Store struct {
	*rootAuthority
	files        *filestore.Store
	writeJSON    func(string, any) error
	log          *slog.Logger
	sink         *stateSinkRef
	lifeMu       sync.Mutex
	uses         int
	releaseSlots map[*FinalizationRelease]struct{}
	closed       bool
	cleanup      runtime.Cleanup
}

// New is the compatibility constructor for callers which already have a valid
// local root. Production composition uses Open to report acquisition errors.
func New(files *filestore.Store, log *slog.Logger) *Store {
	store, err := Open(files, log)
	if err != nil {
		panic(err)
	}
	return store
}

// Open joins the process-local authority for this resolved Jobs root.
func Open(files *filestore.Store, log *slog.Logger) (*Store, error) {
	if log == nil {
		log = slog.Default()
	}
	root, err := acquireRoot(files)
	if err != nil {
		return nil, err
	}
	store := &Store{rootAuthority: root, files: files, log: log, sink: &stateSinkRef{}}
	store.sink.owner = store
	store.cleanup = runtime.AddCleanup(store, releaseRoot, root)
	return store, nil
}

func path(id string) (string, error) {
	if !validID.MatchString(id) {
		return "", fmt.Errorf("job id %q is not a valid file name", id)
	}
	return Folder + "/" + id + ".json", nil
}

// Read returns one job; a missing job satisfies errors.Is(err, os.ErrNotExist).
func (s *Store) Read(id string) (Job, error) {
	finish, err := s.beginUse()
	if err != nil {
		return Job{}, err
	}
	defer finish()
	rel, err := path(id)
	if err != nil {
		return Job{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.refuseUncertainLocked(id); err != nil {
		return Job{}, err
	}
	var job Job
	err = s.files.ReadJSON(rel, &job)
	return job, err
}

// List returns every active job of kind ("" for all kinds), oldest first,
// each with its own copy of Body. A caller that only reads envelope fields
// should use ListEnvelopes, which copies no bodies.
func (s *Store) List(kind string) ([]Job, error) {
	jobs, err := s.listShared(kind)
	if err != nil {
		return nil, err
	}
	// The index never changes a Body in place (a write replaces the whole
	// entry), so the copy can be made after mu is released.
	for i := range jobs {
		jobs[i] = cloneJob(jobs[i])
	}
	return jobs, nil
}

// ListEnvelopes is List without bodies: Body is nil on every job. It does not
// decode or copy any body, so it is the cheap listing for callers that need
// only kind, state, owner, cause and times; one that must rewrite a job reads
// it whole with Read first.
func (s *Store) ListEnvelopes(kind string) ([]Job, error) {
	jobs, err := s.listShared(kind)
	if err != nil {
		return nil, err
	}
	for i := range jobs {
		jobs[i].Body = nil
	}
	return jobs, nil
}

// listShared returns the matching index entries sorted oldest first. Their
// Body slices are shared with the index and must not be modified.
func (s *Store) listShared(kind string) ([]Job, error) {
	finish, err := s.beginUse()
	if err != nil {
		return nil, err
	}
	defer finish()
	s.mu.Lock()
	if err := s.refuseUncertainListLocked(kind); err != nil {
		s.mu.Unlock()
		return nil, err
	}
	if err := s.awaitActiveLocked(); err != nil {
		s.mu.Unlock()
		return nil, err
	}
	// mu was released while the index was read; the answer may have changed.
	if err := s.refuseUncertainListLocked(kind); err != nil {
		s.mu.Unlock()
		return nil, err
	}
	jobs := make([]Job, 0, len(s.active))
	for _, job := range s.active {
		if (kind == "" && job.Kind != DAGReplayKind) || job.Kind == kind {
			jobs = append(jobs, job)
		}
	}
	s.mu.Unlock()
	sortJobs(jobs)
	return jobs, nil
}

func (s *Store) refuseUncertainListLocked(kind string) error {
	for _, attempt := range s.uncertainWrites {
		if (kind == "" && attempt.job.Kind != DAGReplayKind) || attempt.job.Kind == kind {
			return ErrWriteUnconfirmed
		}
	}
	return nil
}

func cloneJob(job Job) Job {
	job.Body = append([]byte(nil), job.Body...)
	return job
}

// readFolderLocked reads every job file in folder while the caller holds mu.
// A file that cannot be read is collected for logging after the lock is released.
func (s *Store) readFolderLocked(folder, kind string) ([]Job, []jobReadFailure, error) {
	names, err := s.files.List(folder, ".json")
	if err != nil {
		return nil, nil, err
	}
	jobs := make([]Job, 0, len(names))
	var failures []jobReadFailure
	for _, name := range names {
		var job Job
		if err := s.files.ReadJSON(folder+"/"+name, &job); err != nil {
			failures = append(failures, jobReadFailure{file: folder + "/" + name, err: err})
			continue
		}
		if kind == "" || job.Kind == kind {
			jobs = append(jobs, job)
		}
	}
	sortJobs(jobs)
	return jobs, failures, nil
}

type jobReadFailure struct {
	file string
	err  error
}

func (s *Store) logReadFailures(failures []jobReadFailure) {
	for _, failure := range failures {
		s.log.Error("job file unreadable", "module", "jobs", "file", failure.file, "error", failure.err.Error(), "effect", "job skipped; it will not appear in Jobs")
	}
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
	finish, err := s.beginUse()
	if err != nil {
		return 0, err
	}
	defer finish()
	jobs, err := s.ListEnvelopes("")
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
		// The listing carries no bodies; the rewrite needs this job whole.
		job, err := s.Read(job.ID)
		if IsMissing(err) {
			continue
		}
		if err != nil {
			return n, err
		}
		if job.State != StateRunning && job.State != StateHeld {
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
