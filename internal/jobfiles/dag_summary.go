package jobfiles

import (
	"context"
	"errors"
	"log/slog"
	"sort"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const dagSummaryPageSize = 32

type DAGSummaryState string

const (
	DAGSummaryReady      DAGSummaryState = "ready"
	DAGSummaryLoading    DAGSummaryState = "loading"
	DAGSummaryIncomplete DAGSummaryState = "incomplete"
)

type DAGSummaryPage struct {
	State              DAGSummaryState
	Cause              string
	Runs               []seam.DAGRunSummary
	HasMore            bool
	NextBeforeSequence int64
}

type dagSummaryProjector func(Job) (seam.DAGRunSummary, error)

// The published view is immutable. Writers and the background worker share
// the rest of the state under the existing root mutex. Kind == "" in changes
// marks a removal, leaving an invalid DAG body distinguishable from a removal.
type dagSummaryState struct {
	published  atomic.Pointer[dagSummaryView]
	running    atomic.Bool
	retryAt    atomic.Int64
	project    dagSummaryProjector
	generation uint64
	marker     bool
	base       *dagSummaryView
	changes    map[string]Job
}

type dagSummaryView struct {
	state DAGSummaryState
	cause string
	rows  []seam.DAGRunSummary // descending sequence
}

// ReadDAGSummaryPage reads only the published compact catalog. A missing
// catalog starts one background load or backfill per root; readers never join
// that work or the full index. project is DAG's own projection of a run body.
func (s *Store) ReadDAGSummaryPage(ctx context.Context, before int64, project func(Job) (seam.DAGRunSummary, error)) (DAGSummaryPage, error) {
	start := time.Now()
	if ctx == nil || project == nil || before < 0 {
		return DAGSummaryPage{}, errors.New("DAG summary requires a context, projector and non-negative cursor")
	}
	if err := ctx.Err(); err != nil {
		return DAGSummaryPage{}, err
	}
	finish, err := s.beginUse()
	if err != nil {
		return DAGSummaryPage{}, err
	}
	defer finish()
	view := s.dagSummary.published.Load()
	if view == nil {
		view = &dagSummaryView{state: DAGSummaryLoading, cause: "opening_projection"}
	}
	out := DAGSummaryPage{State: view.state, Cause: view.cause}
	lookahead := 0
	if view.state == DAGSummaryReady {
		first := sort.Search(len(view.rows), func(i int) bool { return before == 0 || view.rows[i].Sequence < before })
		end := min(first+dagSummaryPageSize+1, len(view.rows))
		out.HasMore = end-first > dagSummaryPageSize
		if out.HasMore {
			end--
			lookahead = 1
			out.NextBeforeSequence = view.rows[end-1].Sequence
		}
		out.Runs = make([]seam.DAGRunSummary, 0, end-first)
		for _, row := range view.rows[first:end] {
			if row.Progress != nil {
				progress := *row.Progress
				row.Progress = &progress
			}
			if row.EndedAt != nil {
				ended := *row.EndedAt
				row.EndedAt = &ended
			}
			out.Runs = append(out.Runs, row)
		}
	} else {
		s.kickDAGSummary(project)
	}
	s.log.Debug("dag summary page read", "module", "dag", "state", out.State, "cause", out.Cause,
		"before_sequence", before, "rows", len(out.Runs), "lookahead", lookahead, "body_opens", 0,
		"elapsed_us", time.Since(start).Microseconds())
	return out, nil
}

func (s *Store) kickDAGSummary(project dagSummaryProjector) {
	d := &s.dagSummary
	if project == nil || time.Now().UnixNano() < d.retryAt.Load() || !d.running.CompareAndSwap(false, true) {
		return
	}
	finish, err := s.beginUse()
	if err != nil {
		d.running.Store(false)
		return
	}
	go func() {
		defer finish()
		s.refreshDAGSummary(project)
	}()
}

// dagSummaryBeforeMutationLocked raises the crash marker before touching a
// DAG envelope, including when the catalog has not been opened this process.
func (s *Store) dagSummaryBeforeMutationLocked() {
	d := &s.dagSummary
	d.generation++
	if err := s.ensureDAGSummaryMarkerLocked(); err != nil {
		removeErr := s.files.Remove(dagSummaryFile)
		s.logAsync(slog.LevelError, "dag summary pending marker failed", "module", "dag",
			"cause", err, "snapshot_remove_error", removeErr)
	}
}

func (s *Store) ensureDAGSummaryMarkerLocked() error {
	if !s.dagSummary.marker {
		if err := s.writePendingMarker(dagSummaryMarker); err != nil {
			return err
		}
		s.dagSummary.marker = true
	}
	return nil
}

// dagSummaryChangedLocked receives only committed active placements from
// indexPut/indexRemove. A burst keeps only the latest change per id.
func (s *Store) dagSummaryChangedLocked(id string, job Job) {
	d := &s.dagSummary
	d.generation++
	if d.base != nil {
		if d.changes == nil {
			d.changes = make(map[string]Job)
		}
		d.changes[id] = job
	}
	d.retryAt.Store(0)
	d.published.Store(&dagSummaryView{state: DAGSummaryLoading, cause: "run_changed"})
	s.kickDAGSummary(d.project)
}

func (s *Store) dagSummaryUncertainLocked(cause string) {
	d := &s.dagSummary
	d.generation++
	d.base, d.changes = nil, nil
	d.retryAt.Store(0)
	d.published.Store(&dagSummaryView{state: DAGSummaryIncomplete, cause: cause})
	s.kickDAGSummary(d.project)
}
