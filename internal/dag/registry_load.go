package dag

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) loadRegistry(notices *[]func()) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadLocked(notices)
}

// loadLocked enters and returns with mu held. The scan and boot repairs run
// outside mu. Exact writes and lifecycle changes published meanwhile win over
// the bulk snapshot, even if the scan read those files before the changes.
func (s *Store) loadLocked(notices *[]func()) error {
	for s.reg.loading != nil {
		done := s.reg.loading
		s.mu.Unlock()
		<-done
		s.mu.Lock()
	}
	if s.reg.loaded {
		return nil
	}
	done := make(chan struct{})
	s.reg.loading = done
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.reg.loading = nil
		close(done)
	}()
	staged, err := s.loadRuns(notices)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.publishLoadedRunsLocked(staged)
	s.mu.Unlock()
	return nil
}

func (s *Store) publishLoadedRunsLocked(staged map[seam.OpaqueID]*runDoc) {
	for id := range s.reg.dropped {
		delete(staged, id)
	}
	for id, run := range s.reg.runs {
		staged[id] = run
	}
	s.reg.runs, s.reg.loaded, s.reg.dropped = staged, true, nil
}

func (s *Store) putRunLocked(id seam.OpaqueID, run *runDoc) {
	if s.reg.runs == nil {
		s.reg.runs = make(map[seam.OpaqueID]*runDoc)
	}
	delete(s.reg.dropped, id)
	s.reg.runs[id] = run
	s.reg.catalog++
}

func (s *Store) loadRuns(notices *[]func()) (staged map[seam.OpaqueID]*runDoc, err error) {
	started := time.Now()
	var files, runs int
	var bodyBytes int64
	var listDuration time.Duration
	defer func() {
		if err == nil && staged == nil {
			return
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
		return nil, err
	}
	list, err := jobs.List(kindDAG)
	listDuration = time.Since(started)
	if err != nil {
		return nil, err
	}
	files = len(list)
	staged = make(map[seam.OpaqueID]*runDoc, files)
	for _, job := range list {
		bodyBytes += int64(len(job.Body))
		run, err := decodeRun(job)
		if err != nil {
			*notices = append(*notices, func() {
				s.log.Error("dag run file unreadable", "module", "dag", "job_id", job.ID, "error", err.Error(), "effect", "run skipped at load")
			})
			continue
		}
		state := envelopeState(run)
		if (run.StopRequested && !terminalGoalDAGRun(run.State)) || job.State != state || job.Cause != runCause(run, state) {
			run = s.repairLoadedRun(job, run, notices)
		}
		staged[run.RunID] = run
	}
	runs = len(staged)
	return staged, nil
}

func (s *Store) repairLoadedRun(job jobfiles.Job, run *runDoc, notices *[]func()) *runDoc {
	finish, err := s.beginExactRunWrite(run.RunID)
	if err != nil {
		*notices = append(*notices, func() {
			s.log.Warn("DAG bulk repair could not acquire run placement", "module", "dag", "run_id", run.RunID, "cause", diagnosticCause(err))
		})
		return run
	}
	defer finish()
	rl := s.runLock(run.RunID)
	rl.Lock()
	defer rl.Unlock()
	s.mu.Lock()
	changed := s.reg.runs[run.RunID] != nil || s.reg.dropped[run.RunID]
	s.mu.Unlock()
	if changed {
		return run // the publication overlay will replace or remove this candidate
	}
	repaired, saved := s.settleStoppedAtLoad(run, job, notices)
	if !saved {
		s.matchEnvelope(run, job, notices)
	}
	return repaired
}
