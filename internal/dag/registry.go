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
	lastSeq int64 // last run sequence handed out by insert, so two inserts at once get distinct ones
	holdSeq int64 // last worker-hold sequence handed out, so two runs opening holds at once get distinct ones
}

func (s *Store) jobs() (*jobfiles.Store, error) {
	if s.homes == nil || s.homes.Jobs == nil {
		return nil, invalid("jobs_home_missing", "The jobs home is not open.")
	}
	return s.homes.Jobs, nil
}

// loadLocked reads every dag job file once. A file that cannot be decoded is
// logged with its cause and left out; it never hides the other runs.
func (s *Store) loadLocked(notices *[]func()) (err error) {
	if s.reg.loaded {
		return nil
	}
	started := time.Now()
	var files, runs int
	var bodyBytes int64
	var listDuration time.Duration
	defer func() {
		if err == nil && !s.reg.loaded {
			return // an interrupted load never counts as a completed sample
		}
		elapsed := time.Since(started)
		*notices = append(*notices, func() {
			fields := []any{"module", "dag", "receipt", true, "files", files, "runs", runs, "body_bytes", bodyBytes,
				"list_ms", listDuration.Milliseconds(), "elapsed_ms", elapsed.Milliseconds()}
			if err != nil {
				s.log.Warn("dag runs load failed", append(fields, "cause", err)...)
				return
			}
			s.log.Info("dag runs loaded", fields...)
		})
	}()
	jobs, err := s.jobs()
	if err != nil {
		return err
	}
	list, err := jobs.List(kindDAG)
	listDuration = time.Since(started)
	if err != nil {
		return err
	}
	files = len(list)
	s.reg.runs = make(map[seam.OpaqueID]*runDoc, files)
	for _, j := range list {
		bodyBytes += int64(len(j.Body))
		var r runDoc
		if err := json.Unmarshal(j.Body, &r); err != nil || r.RunID == "" {
			id, cause := j.ID, fmt.Sprint(err)
			*notices = append(*notices, func() {
				s.log.Error("dag run file unreadable", "module", "dag", "job_id", id, "error", cause, "effect", "run skipped at load")
			})
			continue
		}
		run, saved := s.settleStoppedAtLoad(&r, notices)
		s.reg.runs[r.RunID] = run
		if !saved {
			s.matchEnvelope(run, j, notices)
		}
	}
	s.reg.loaded = true
	runs = len(s.reg.runs)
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

func (s *Store) persistDeferred(r *runDoc, notices *[]func()) error {
	_, err := s.persistDeferredAttempt(r, notices)
	return err
}

// persistDeferredAttempt writes the run file with no prior state to compare
// (load-time repairs, log-export index). See persistRunFile.
func (s *Store) persistDeferredAttempt(r *runDoc, notices *[]func()) (attempted bool, err error) {
	attempted, _, err = s.persistRunFile(r, nil, notices)
	return attempted, err
}
func cloneRun(r *runDoc) (*runDoc, error) {
	b, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	var c runDoc
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, err
	}
	if err := copyNativeRetryHostActors(r, &c); err != nil {
		return nil, err
	}
	if err := copyPendingAdmissionHostFields(r, &c); err != nil {
		return nil, err
	}
	return &c, nil
}

// read gives fn the current run. fn must treat it as read-only.
func (s *Store) read(id seam.OpaqueID, fn func(*runDoc) error) error {
	return s.readWithNotices(id, fn, nil)
}

// readWithNotices lets an outer admission owner defer load diagnostics until
// its own lock is released. Its caller flushes on success, error and panic.
func (s *Store) readWithNotices(id seam.OpaqueID, fn func(*runDoc) error, deferred *[]func()) error {
	var notices []func()
	s.mu.Lock()
	defer func() {
		original := recover()
		s.mu.Unlock()
		defer func() {
			if original != nil {
				panic(original)
			}
		}()
		if deferred != nil {
			*deferred = append(*deferred, notices...)
		} else {
			flushRunNotices(&notices)
		}
	}()
	if err := s.loadLocked(&notices); err != nil {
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
	var notices []func()
	s.mu.Lock()
	defer func() {
		original := recover()
		s.mu.Unlock()
		defer func() {
			if original != nil {
				panic(original)
			}
		}()
		flushRunNotices(&notices)
	}()
	if err := s.loadLocked(&notices); err != nil {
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
