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

// loadShared is load for a reader that does not otherwise hold s.mu. Every
// goal file write holds s.mu, and Windows refuses to rename over a file that
// another handle has open, so a reader outside the lock can fail a write
// (witnessed 2026-11-02: completion accounting read the goal file while the
// same operation's next request saved its usage membership).
func (s *Store) loadShared(id seam.OpaqueID) (*goal, error) {
	asked := time.Now()
	job, wait, hold, err := s.readJobShared(id)
	if err != nil {
		s.noteSlow("load_shared", id, len(job.Body), wait, hold, "result", "error")
		return nil, err
	}
	// Decoding works on the copy just read and touches no store state, so it
	// runs after the lock is released: a 10 MB body no longer queues every
	// other goal writer behind this reader's JSON decode.
	decoding := time.Now()
	g, err := decodeGoal(job)
	s.noteSlow("load_shared", id, len(job.Body), wait, hold, "decode_ms", time.Since(decoding).Milliseconds(), "total_ms", time.Since(asked).Milliseconds())
	return g, err
}

// readJobShared reads the goal's file under s.mu (the file read is what the
// lock protects) and reports how long it waited for the lock and held it.
func (s *Store) readJobShared(id seam.OpaqueID) (job jobfiles.Job, wait, hold time.Duration, err error) {
	asked := time.Now()
	s.mu.Lock()
	acquired := time.Now()
	wait = acquired.Sub(asked)
	defer func() { s.mu.Unlock(); hold = time.Since(acquired) }()
	job, err = s.readJob(id)
	return job, wait, 0, err
}

// load reads one goal file. A missing goal is reported with its id. The caller
// holds s.mu (or uses loadShared), so no read overlaps a write of the file.
func (s *Store) load(id seam.OpaqueID) (*goal, error) {
	started := time.Now()
	job, err := s.readJob(id)
	if err != nil {
		return nil, err
	}
	g, err := decodeGoal(job)
	s.noteSlow("load", id, len(job.Body), 0, time.Since(started))
	return g, err
}

// readJob reads the goal's job file and checks it is a goal. The caller holds s.mu.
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

// all returns every goal, oldest first.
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
// caller holds s.mu.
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
	s.noteSlow("save", seam.OpaqueID(job.ID), len(job.Body), 0, time.Since(started), "write_ms", time.Since(writing).Milliseconds())
	return nil
}

// mutate is the single write path for an existing goal: load, change, save,
// all under the store lock so two writers of one goal never interleave.
func (s *Store) mutate(id seam.OpaqueID, change func(*goal) error) error {
	asked := time.Now()
	s.mu.Lock()
	acquired := time.Now()
	size := 0
	defer func() {
		hold := time.Since(acquired)
		s.mu.Unlock()
		s.noteSlow("mutate", id, size, acquired.Sub(asked), hold)
	}()
	g, err := s.load(id)
	if err != nil {
		return err
	}
	size = len(g.read.Body)
	if err = change(g); err != nil {
		return err
	}
	return s.save(g)
}

// findDecision locates a continuation decision by id across all goals.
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
