package jobfiles

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	dagSummaryFile    = "jobs-index/dag-summary.json"
	dagSummaryMarker  = "jobs-index/dag-summary.pending"
	dagSummaryVersion = 1
)

type dagSummaryDoc struct {
	Version int                  `json:"version"`
	Rows    []seam.DAGRunSummary `json:"rows"`
}

type dagSummaryWork struct {
	generation uint64
	base       *dagSummaryView
	changes    map[string]Job
}

type dagSummaryReads struct {
	listed, opened, cached, bodyCount, problems int
	bodyBytes                                   int64
}

func (s *Store) refreshDAGSummary(project dagSummaryProjector) {
	d := &s.dagSummary
	for {
		s.mu.Lock()
		d.project = project
		if s.dagWritesInFlightLocked() {
			d.running.Store(false)
			s.mu.Unlock()
			return
		}
		work := dagSummaryWork{generation: d.generation, base: d.base, changes: make(map[string]Job, len(d.changes))}
		for id, job := range d.changes {
			work.changes[id] = job
		}
		s.mu.Unlock()

		start := time.Now()
		rows, source, cause, reads, err := s.buildDAGSummary(work, project)
		var saveErr, markerErr error
		if err == nil && source != "disk" {
			s.mu.Lock()
			if d.generation != work.generation {
				s.mu.Unlock()
				s.logDAGSummarySuperseded(source, reads, start)
				continue
			}
			// Establish the marker even on a first backfill. A write that
			// supersedes this save can then leave the marker in place.
			markerErr = s.ensureDAGSummaryMarkerLocked()
			s.mu.Unlock()
			if markerErr == nil {
				saveErr = s.files.WriteJSON(dagSummaryFile, dagSummaryDoc{Version: dagSummaryVersion, Rows: rows})
			}
		}

		s.mu.Lock()
		if d.generation != work.generation {
			s.mu.Unlock()
			s.logDAGSummarySuperseded(source, reads, start)
			continue
		}
		if err == nil {
			if source != "disk" && saveErr == nil && markerErr == nil && d.marker {
				markerErr = s.files.Remove(dagSummaryMarker)
				d.marker = markerErr != nil
			}
			view := &dagSummaryView{state: DAGSummaryReady, rows: rows}
			d.base, d.changes = view, nil
			d.published.Store(view)
		} else {
			d.base, d.changes = nil, nil
			d.retryAt.Store(time.Now().Add(time.Second).UnixNano())
			d.published.Store(&dagSummaryView{state: DAGSummaryIncomplete, cause: err.Error()})
		}
		d.running.Store(false)
		s.mu.Unlock()

		log := s.log.Info
		if err != nil || saveErr != nil || markerErr != nil {
			log = s.log.Warn
		}
		log("dag summary refresh", "module", "dag", "source", source, "cause", cause,
			"error", err, "save_error", saveErr, "marker_error", markerErr, "rows", len(rows), "files_listed", reads.listed,
			"files_opened", reads.opened, "files_cached", reads.cached, "body_count", reads.bodyCount, "body_bytes", reads.bodyBytes,
			"problems", reads.problems, "elapsed_ms", time.Since(start).Milliseconds())
		return
	}
}

func (s *Store) logDAGSummarySuperseded(source string, reads dagSummaryReads, start time.Time) {
	s.log.Debug("dag summary work superseded", "module", "dag", "source", source, "cause", "run_changed",
		"files_opened", reads.opened, "body_count", reads.bodyCount, "elapsed_ms", time.Since(start).Milliseconds())
}

func (s *Store) dagWritesInFlightLocked() bool {
	for _, entry := range s.writesInFlight {
		if entry.job.Kind == TrackedDAGKind {
			return true
		}
	}
	return false
}

func (s *Store) buildDAGSummary(work dagSummaryWork, project dagSummaryProjector) ([]seam.DAGRunSummary, string, string, dagSummaryReads, error) {
	cause := "run_changed"
	if work.base != nil {
		rows, err := applyDAGSummaryChanges(work.base.rows, work.changes, project)
		return rows, "committed_changes", cause, dagSummaryReads{}, err
	}
	if work.generation == 0 {
		rows, err := s.loadDAGSummary()
		if err == nil {
			return rows, "disk", "", dagSummaryReads{}, nil
		}
		cause = err.Error()
	}
	rows, reads, err := s.backfillDAGSummary(project)
	return rows, "backfill", cause, reads, err
}

func (s *Store) loadDAGSummary() ([]seam.DAGRunSummary, error) {
	marker, err := s.files.Path(dagSummaryMarker)
	if err != nil {
		return nil, err
	}
	if _, err = os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		if err == nil {
			err = errors.New("pending_marker")
		}
		return nil, err
	}
	var doc dagSummaryDoc
	if err = s.files.ReadJSON(dagSummaryFile, &doc); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			err = errors.New("projection_missing")
		}
		return nil, err
	}
	if doc.Version != dagSummaryVersion || doc.Rows == nil {
		return nil, errors.New("projection_version_or_rows_invalid")
	}
	return doc.Rows, orderDAGSummary(doc.Rows)
}

func (s *Store) backfillDAGSummary(project dagSummaryProjector) ([]seam.DAGRunSummary, dagSummaryReads, error) {
	rows := []seam.DAGRunSummary{}
	var reads dagSummaryReads
	var firstProblem error
	_, counts, err := s.ScanRetainedHot(context.Background(), TrackedDAGKind, func(entry RetainedEntry) error {
		if entry.Problem != "" {
			reads.problems++
			if firstProblem == nil {
				firstProblem = fmt.Errorf("job %q: %s: %w", entry.ID, entry.Problem, entry.Err)
			}
		} else if !entry.Archived && entry.Job.Kind == TrackedDAGKind {
			reads.bodyCount++
			reads.bodyBytes += int64(len(entry.Job.Body))
			row, err := project(entry.Job)
			if err != nil {
				reads.problems++
				if firstProblem == nil {
					firstProblem = fmt.Errorf("run %s: %w", entry.Job.ID, err)
				}
			} else {
				rows = append(rows, row)
			}
		}
		return nil
	})
	reads.listed, reads.opened, reads.cached = counts.Listed, counts.Read, counts.Kept
	if err == nil {
		err = firstProblem
	}
	if err == nil {
		err = orderDAGSummary(rows)
	}
	if err != nil {
		return nil, reads, err
	}
	return rows, reads, nil
}

func applyDAGSummaryChanges(base []seam.DAGRunSummary, changes map[string]Job, project dagSummaryProjector) ([]seam.DAGRunSummary, error) {
	rows := make([]seam.DAGRunSummary, 0, len(base)+len(changes))
	for _, row := range base {
		if _, changed := changes[string(row.RunID)]; !changed {
			rows = append(rows, row)
		}
	}
	for id, job := range changes {
		if job.Kind == "" {
			continue // removal
		}
		row, err := project(job)
		if err != nil {
			return nil, fmt.Errorf("run %s: %w", id, err)
		}
		rows = append(rows, row)
	}
	return rows, orderDAGSummary(rows)
}

func orderDAGSummary(rows []seam.DAGRunSummary) error {
	sort.Slice(rows, func(i, j int) bool { return rows[i].Sequence > rows[j].Sequence })
	ids := make(map[seam.OpaqueID]struct{}, len(rows))
	for i, row := range rows {
		if !validID.MatchString(string(row.RunID)) || row.Sequence <= 0 || row.State == "" || row.Progress == nil {
			return fmt.Errorf("invalid summary for run %q", row.RunID)
		}
		if i > 0 && row.Sequence == rows[i-1].Sequence {
			return fmt.Errorf("duplicate run sequence %d", row.Sequence)
		}
		if _, exists := ids[row.RunID]; exists {
			return fmt.Errorf("duplicate run id %q", row.RunID)
		}
		ids[row.RunID] = struct{}{}
	}
	return nil
}
