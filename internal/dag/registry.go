package dag

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// errNoChange, returned from a mutate callback, means nothing needed to
// change: the run is neither rewritten nor is an error reported.
var errNoChange = errors.New("dag: no change")

// kindDAG is the jobs-home kind of every run file this package owns.
const kindDAG = "dag"

// registry is the in-process copy of every run Body. The Store mutex guards
// it; nothing outside this file touches the files directly.
type registry struct {
	loaded  bool
	runs    map[seam.OpaqueID]*runDoc
	catalog int64 // in-process change counter for snapshots; resets at exit
}

func (s *Store) jobs() (*jobfiles.Store, error) {
	if s.homes == nil || s.homes.Jobs == nil {
		return nil, invalid("jobs_home_missing", "The jobs home is not open.")
	}
	return s.homes.Jobs, nil
}

// loadLocked reads every dag job file once. A file that cannot be decoded is
// logged with its cause and left out; it never hides the other runs.
func (s *Store) loadLocked() error {
	if s.reg.loaded {
		return nil
	}
	jobs, err := s.jobs()
	if err != nil {
		return err
	}
	list, err := jobs.List(kindDAG)
	if err != nil {
		return err
	}
	s.reg.runs = make(map[seam.OpaqueID]*runDoc, len(list))
	for _, j := range list {
		var r runDoc
		if err := json.Unmarshal(j.Body, &r); err != nil || r.RunID == "" {
			s.log.Error("dag run file unreadable", "module", "dag", "job_id", j.ID, "error", fmt.Sprint(err), "effect", "run skipped at load")
			continue
		}
		s.reg.runs[r.RunID] = &r
		s.matchEnvelope(&r, j)
	}
	s.reg.loaded = true
	s.log.Info("dag runs loaded", "module", "dag", "runs", len(s.reg.runs))
	return nil
}

func envelopeState(r *runDoc) string {
	switch r.State {
	case "completed":
		return jobfiles.StateDone
	case "failed":
		return jobfiles.StateFailed
	case "cancelled":
		return jobfiles.StateCancelled
	case "interrupted":
		return jobfiles.StateInterrupted
	case "held":
		return jobfiles.StateHeld
	}
	return jobfiles.StateRunning
}

func (s *Store) persist(r *runDoc) error {
	jobs, err := s.jobs()
	if err != nil {
		return err
	}
	body, err := json.Marshal(r)
	if err != nil {
		return err
	}
	created := parseTime(r.CreatedAt)
	state := envelopeState(r)
	return jobs.Write(jobfiles.Job{ID: string(r.RunID), Kind: kindDAG, Title: r.Title, State: state, Cause: runCause(r, state), CreatedAt: created,
		Owner: jobfiles.Owner{ConversationID: string(r.Parent.ConversationID), StandingAgentID: string(r.Parent.StandingAgentID)}, Body: body})
}

func cloneRun(r *runDoc) (*runDoc, error) {
	b, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	var c runDoc
	return &c, json.Unmarshal(b, &c)
}

// mutate runs fn on a private copy of the run. Only if fn returns nil is the
// copy written to the run's file and swapped in; fn must not call the
// conversation store, which may call back into this Store.
func (s *Store) mutate(id seam.OpaqueID, fn func(*runDoc) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(); err != nil {
		return err
	}
	r, ok := s.reg.runs[id]
	if !ok {
		return invalid("run_missing", "The DAG run does not exist.")
	}
	c, err := cloneRun(r)
	if err != nil {
		return err
	}
	if err := fn(c); err != nil {
		if errors.Is(err, errNoChange) {
			return nil
		}
		return err
	}
	if err := s.persist(c); err != nil {
		s.log.Error("dag run write failed", "module", "dag", "run_id", id, "error", err.Error(), "effect", "change not saved")
		return err
	}
	s.reg.runs[id] = c
	s.reg.catalog++
	return nil
}

// insert adds a new run, assigning the next sequence.
func (s *Store) insert(r *runDoc) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(); err != nil {
		return err
	}
	for _, o := range s.reg.runs {
		if o.Sequence >= r.Sequence {
			r.Sequence = o.Sequence + 1
		}
	}
	if r.Sequence == 0 {
		r.Sequence = 1
	}
	if err := s.persist(r); err != nil {
		return err
	}
	s.reg.runs[r.RunID] = r
	s.reg.catalog++
	return nil
}

// read gives fn the current run. fn must treat it as read-only.
func (s *Store) read(id seam.OpaqueID, fn func(*runDoc) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(); err != nil {
		return err
	}
	r, ok := s.reg.runs[id]
	if !ok {
		return invalid("run_missing", "The DAG run does not exist.")
	}
	return fn(r)
}

// readAll gives fn every run in ascending sequence order.
func (s *Store) readAll(fn func([]*runDoc) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(); err != nil {
		return err
	}
	all := make([]*runDoc, 0, len(s.reg.runs))
	for _, r := range s.reg.runs {
		all = append(all, r)
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Sequence < all[j].Sequence })
	return fn(all)
}

func (s *Store) catalogRevision() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reg.catalog
}

// appendLog adds a bounded log line to the run copy. outcome belongs to this
// transition's qualified observation, never to a later task state.
func (r *runDoc) appendLog(event, task, attempt, reason string, outcome seam.Outcome) *logDoc {
	r.NextLog++
	r.Logs = append(r.Logs, logDoc{Sequence: r.NextLog, TaskID: task, AttemptID: attempt, Event: event, Reason: reason, CreatedAt: now(), Outcome: string(outcome)})
	if len(r.Logs) > maxLogs {
		r.Logs = append([]logDoc(nil), r.Logs[len(r.Logs)-maxLogs:]...)
	}
	return &r.Logs[len(r.Logs)-1]
}

var _ = time.Now
