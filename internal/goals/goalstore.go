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
	g, err := decodeGoal(job)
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
	jobs, err := s.jobs()
	if err != nil {
		return nil, err
	}
	list, err := jobs.List(KindGoal)
	if err != nil {
		return nil, err
	}
	out := make([]*goal, 0, len(list))
	for _, job := range list {
		if skip != nil && skip(job) {
			continue
		}
		g, err := decodeGoal(job)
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

// save writes the goal file unless it would write exactly what was read. The
// caller holds the goal's lock (lockGoal), so no other writer of this goal's
// file runs at once.
func (s *Store) save(g *goal) error {
	started := time.Now()
	jobs, err := s.jobs()
	if err != nil {
		return err
	}
	job, err := g.encode()
	if err != nil {
		return err
	}
	if unchangedOnDisk(g.read, job) {
		s.noteUnchangedSave(job.ID)
		s.settleStaged(g.id(), g.body.Memberships)
		return nil
	}
	writing := time.Now()
	if err = jobs.Write(job); err != nil {
		return err
	}
	g.job.UpdatedAt = time.Now().UTC()
	g.read = job
	s.noteRewrite(job.ID)
	s.written()
	if n := s.settleStaged(g.id(), g.body.Memberships); n > 0 {
		trigger := g.trigger
		if trigger == "" {
			trigger = "goal_write"
		}
		s.logEvent("goal usage attribution flushed", "goal_id", job.ID, "attempts", n, "bytes", len(job.Body),
			"elapsed_ms", time.Since(writing).Milliseconds(), "trigger", trigger)
	}
	s.noteSlow("save", seam.OpaqueID(job.ID), len(job.Body), time.Since(started), "write_ms", time.Since(writing).Milliseconds())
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
