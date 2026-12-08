package goals

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// saveFault, set only by tests, fails a goal's save before anything is written.
var saveFault func(goalID seam.OpaqueID) error

func (s *Store) jobs() (*jobfiles.Store, error) {
	if s == nil || s.homes == nil {
		return nil, fmt.Errorf("goals: authority unavailable")
	}
	return s.homes.Jobs, nil
}

// load reads one goal file. A missing goal is reported with its id. It takes no
// lock: jobfiles replaces the file whole and serializes that against its own
// reads, so a reader sees the goal before or after a write, never half of one
// (goal_locks.go). A writer calls it under the goal's lock (lockGoal, mutate),
// which is what keeps its load-change-save from interleaving with another
// writer of the same goal. Decoding works on the copy just read and touches no
// store state.
func (s *Store) load(id seam.OpaqueID) (*goal, error) {
	started := time.Now()
	job, err := s.readJob(id)
	if err != nil {
		return nil, err
	}
	g, err := s.decode(job, true)
	s.noteSlow("load", id, len(job.Body), time.Since(started))
	if err == nil {
		s.overlay(g)
	}
	return g, err
}

// readJob reads the goal's job file and checks it is a goal.
func (s *Store) readJob(id seam.OpaqueID) (jobfiles.Job, error) {
	jobs, err := s.jobs()
	if err != nil {
		return jobfiles.Job{}, err
	}
	job, err := jobs.Read(string(id))
	if err != nil {
		if jobfiles.IsMissing(err) {
			return jobfiles.Job{}, refuse(seam.CodeJobMissing, "goals: goal %s does not exist", id)
		}
		return jobfiles.Job{}, err
	}
	if job.Kind != KindGoal {
		return jobfiles.Job{}, refuse(seam.CodeJobMissing, "goals: job %s is a %s job, not a goal", id, job.Kind)
	}
	return job, nil
}

// all returns every goal, oldest first. It takes no lock: it is the goal files as the
// jobs index holds them now, each goal whole.
func (s *Store) all() ([]*goal, error) { return s.allExcept(nil) }

// allExcept returns every goal whose file the skip rule does not leave out,
// oldest first. A skipped file is not decoded.
func (s *Store) allExcept(skip func(jobfiles.Job) bool) ([]*goal, error) {
	started := time.Now()
	list, err := s.goalJobs()
	if err != nil {
		return nil, err
	}
	listed := time.Now()
	out := make([]*goal, 0, len(list))
	defer func() {
		bytes := 0
		for _, job := range list {
			bytes += len(job.Body)
		}
		s.noteSlow("list", "", bytes, time.Since(started), "goals", len(out), "list_ms", listed.Sub(started).Milliseconds())
	}()
	for _, job := range list {
		if skip != nil && skip(job) {
			continue
		}
		g, err := s.decode(job, true)
		if err != nil {
			return nil, err
		}
		s.overlay(g)
		out = append(out, g)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].job.CreatedAt.Equal(out[j].job.CreatedAt) {
			return out[i].job.CreatedAt.Before(out[j].job.CreatedAt)
		}
		return out[i].job.ID < out[j].job.ID
	})
	return out, nil
}

// decode reads a goal file's body and lays the goal's history over it (history_entry.go). keep says whether the
// process remembers that history; a goal read from the archive is read and let go.
func (s *Store) decode(job jobfiles.Job, keep bool) (*goal, error) {
	g, err := decodeGoal(job)
	if err != nil {
		return nil, err
	}
	if err = s.hist.attach(g, keep); err != nil {
		return nil, err
	}
	if keep && g.hist.isLegacy() {
		s.moveLegacyInBackground(g.id())
	}
	return g, nil
}

// save writes the goal: the history records that changed are appended to its sidecar and the small goal file
// is replaced, unless nothing changed (history_save.go). The caller holds the goal's lock (lockGoal), so no
// other writer of this goal runs at once. Its cost is the size of the change, not of the goal's history.
func (s *Store) save(g *goal) error {
	if saveFault != nil {
		if err := saveFault(g.id()); err != nil {
			return err
		}
	}
	started := time.Now()
	jobs, err := s.jobs()
	if err != nil {
		return err
	}
	s.cache.writing.Add(1)
	out, err := s.hist.save(jobs, g)
	s.cache.writing.Add(-1)
	if err != nil {
		return err
	}
	if out.fileWritten {
		s.cache.put(g.read)
	}
	id := g.id()
	if out.skipped {
		s.noteUnchangedSave(string(id))
		s.settleStagedUnallocated(id, g.body.Unallocated)
		s.settleStaged(id, g.body.Memberships)
		return nil
	}
	if out.fileWritten {
		s.noteRewrite(string(id))
		s.written()
	}
	trigger := g.trigger
	if trigger == "" {
		trigger = "goal_write"
	}
	s.settleStagedUnallocated(id, g.body.Unallocated)
	n := s.settleStaged(id, g.body.Memberships)
	if n > 0 {
		s.logEvent("goal usage attribution flushed", "goal_id", string(id), "attempts", n, "bytes", out.fileBytes, "history_bytes_appended", out.appended,
			"elapsed_ms", time.Since(started).Milliseconds(), "trigger", trigger)
	}
	s.logEvent("goal saved", "goal_id", string(id), "file_written", out.fileWritten, "file_bytes", out.fileBytes, "history_records", out.records,
		"history_bytes_appended", out.appended, "history_bytes", out.historyBytes, "usage_attempts_flushed", n, "trigger", trigger,
		"elapsed_ms", time.Since(started).Milliseconds())
	s.noteSlow("save", id, out.fileBytes+int(out.historyBytes), time.Since(started))
	s.releaseResumedChildConversations(g)
	return nil
}

// mutate is the single write path for an existing goal: load, change, save,
// all under that goal's lock so two writers of one goal never interleave and
// no other goal waits for it. site names the caller in the slow-lock line.
func (s *Store) mutate(id seam.OpaqueID, change func(*goal) error) error {
	defer s.lockGoal(id, savingCaller())()
	g, err := s.load(id)
	if err != nil {
		return err
	}
	if err = change(g); err != nil {
		return err
	}
	return s.save(g)
}

// findDecision locates a continuation decision by id across all goals. It is a
// lock-free scan: a caller that changes the goal it finds locks that goal and
// loads it again (decisions are only ever added, so the one found stays).
func (s *Store) findDecision(id seam.OpaqueID) (*goal, int, error) {
	goals, err := s.all()
	if err != nil {
		return nil, 0, err
	}
	for _, g := range goals {
		for i := range g.body.Decisions {
			if g.body.Decisions[i].DecisionID == id {
				return g, i, nil
			}
		}
	}
	return nil, 0, fmt.Errorf("goals: continuation decision %s does not exist", id)
}

// errNothingToSave is returned by a mutate callback that found the change
// already in the goal; mutate returns it without writing.
var errNothingToSave = errors.New("goals: nothing to save")

func jsonUnmarshal(text string, v any) error { return json.Unmarshal([]byte(text), v) }

func mustJSON(value any) string {
	data, _ := json.Marshal(value)
	return string(data)
}

func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }
