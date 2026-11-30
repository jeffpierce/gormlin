package palace

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const maxIndexActivityRuns = 100

type indexActivityHandle struct {
	database, runID string
	attempt         int
	reserved        bool
}

// ReadIndexActivity is a side-effect-free owner observation. It never loads
// snapshots from disk, reconciles retained state, or changes a run.
func (s *IndexService) ReadIndexActivity(ctx context.Context) (seam.PalaceIndexActivitySnapshot, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		s.activityUnavailable("observation_cancelled", "error", err.Error())
		return seam.PalaceIndexActivitySnapshot{}, err
	}
	if s == nil || s.store == nil {
		s.activityUnavailable("service_unavailable")
		return seam.PalaceIndexActivitySnapshot{Observed: time.Now().UTC()}, errors.New("Palace index activity is unavailable")
	}
	now := time.Now().UTC()
	out := seam.PalaceIndexActivitySnapshot{Observed: now, Available: true, Runs: make([]seam.PalaceIndexActivity, 0, maxIndexActivityRuns)}
	// Store ownership is acquired first. No disk load or other I/O is allowed
	// here; both maps are already populated by the native service lifecycle.
	// Each acquisition is timed: this call does no I/O, so a long read is a wait
	// on another holder and must not be reported as index work.
	storeLockStart := time.Now()
	s.store.mu.RLock()
	out.StoreLockWaitMS = time.Since(storeLockStart).Milliseconds()
	indexLockStart := time.Now()
	s.mu.Lock()
	out.IndexLockWaitMS = time.Since(indexLockStart).Milliseconds()
	defer s.mu.Unlock()
	defer s.store.mu.RUnlock()
	closing := s.closed
	out.Closing = closing
	out.Available = !closing
	if closing {
		// Closing is not a fault, but it does make the aggregate unavailable to
		// its consumer, so the reason is on the record either way.
		s.store.semanticDiagnostic("info", "palace index activity", "action", "index_activity",
			"outcome", "unavailable", "cause", "service_closing", "owners", len(s.active))
	}
	if len(s.active) > maxIndexActivityRuns || len(s.runtimeErrors) > maxIndexActivityRuns || len(s.unresolvedDatabases) > maxIndexActivityRuns {
		out.Available = false
		s.activityUnavailable("bounded_observation_exceeded", "owners", len(s.active),
			"runtime_failures", len(s.runtimeErrors), "unresolved", len(s.unresolvedDatabases), "bound", maxIndexActivityRuns)
		return out, fmt.Errorf("Palace index activity exceeded bounded observation")
	}
	for database := range s.unresolvedDatabases {
		out.Available = false
		s.activityUnavailable("snapshot_unresolved", "database", database)
		return out, fmt.Errorf("Palace index snapshot for database %q is unresolved", database)
	}
	handles := make([]indexActivityHandle, 0, len(s.active))
	for database, handle := range s.active {
		if handle == nil || handle.runID == "" {
			out.Available = false
			s.activityUnavailable("owner_unresolved", "database", database)
			return out, fmt.Errorf("Palace index owner for database %q is unresolved", database)
		}
		handles = append(handles, indexActivityHandle{database: database, runID: handle.runID, attempt: handle.attempt, reserved: handle.cancel == nil})
	}
	failed := make(map[string]struct{}, len(s.runtimeErrors))
	for key := range s.runtimeErrors {
		failed[key] = struct{}{}
	}
	seen := make(map[string]struct{}, len(handles)+len(failed))
	for _, handle := range handles {
		key := indexRuntimeKey(handle.database, handle.runID)
		seen[key] = struct{}{}
		run, ok := loadedIndexRunLocked(s.store, handle.database, handle.runID)
		if !ok {
			if handle.reserved && !closing {
				out.Runs = append(out.Runs, seam.PalaceIndexActivity{Database: handle.database, RunID: handle.runID, Attempt: handle.attempt, State: indexStateQueued, Observed: now})
				continue
			}
			state := "unavailable" // no native run record is loaded for this handle
			if closing {
				state = indexStateInterrupted
			}
			out.Runs = append(out.Runs, seam.PalaceIndexActivity{Database: handle.database, RunID: handle.runID, State: state, Observed: now})
			continue
		}
		if run.Database != handle.database || run.RunID != handle.runID {
			out.Runs = append(out.Runs, seam.PalaceIndexActivity{Database: handle.database, RunID: handle.runID, State: "unavailable", Observed: now})
			continue
		}
		if !stateIsLive(run.State) {
			continue // terminal native state wins a lingering handle
		}
		if closing || (handle.attempt > 0 && handle.attempt != run.Attempt) {
			out.Runs = append(out.Runs, seam.PalaceIndexActivity{Database: handle.database, RunID: handle.runID, Attempt: run.Attempt, State: indexStateInterrupted, Observed: now})
			continue
		}
		if _, failedRun := failed[key]; failedRun {
			out.Runs = append(out.Runs, seam.PalaceIndexActivity{Database: handle.database, RunID: handle.runID, Attempt: run.Attempt, State: "failed", Observed: now})
			continue
		}
		out.Runs = append(out.Runs, seam.PalaceIndexActivity{Database: handle.database, RunID: handle.runID, Attempt: run.Attempt, State: run.State, Observed: now})
	}
	for key := range failed {
		if _, ok := seen[key]; ok {
			continue
		}
		parts := strings.SplitN(key, "\x00", 2)
		if len(parts) != 2 {
			out.Available = false
			s.activityUnavailable("runtime_failure_identity_unresolved", "runtime_failures", len(failed))
			return out, fmt.Errorf("Palace index runtime failure identity is unresolved")
		}
		run, ok := loadedIndexRunLocked(s.store, parts[0], parts[1])
		if !ok {
			out.Available = false
			s.activityUnavailable("run_unavailable", "database", parts[0], "run_id", parts[1])
			return out, fmt.Errorf("Palace index run %q/%q is unavailable", parts[0], parts[1])
		}
		if run.Database != parts[0] || run.RunID != parts[1] {
			out.Available = false
			s.activityUnavailable("runtime_failure_identity_mismatch", "database", parts[0], "run_id", parts[1],
				"native_database", run.Database, "native_run_id", run.RunID)
			return out, fmt.Errorf("Palace index runtime failure identity does not match its native run")
		}
		seen[key] = struct{}{}
		if stateIsLive(run.State) {
			out.Runs = append(out.Runs, seam.PalaceIndexActivity{Database: parts[0], RunID: parts[1], Attempt: run.Attempt, State: "failed", Observed: now})
		}
	}
	if len(out.Runs) > maxIndexActivityRuns {
		out.Truncated = true
		out.Available = false
		s.activityUnavailable("bounded_rows_exceeded", "rows", len(out.Runs), "bound", maxIndexActivityRuns)
		return out, fmt.Errorf("Palace index activity exceeded bounded row observation")
	}
	if closing {
		return out, nil
	}
	return out, nil
}

// activityUnavailable records why an aggregate index observation could not be
// trusted. The global work consumer leaves index runs out of its counts on any
// of these, so the exact cause has to survive here or nowhere.
func (s *IndexService) activityUnavailable(cause string, args ...any) {
	if s == nil {
		return
	}
	s.store.semanticDiagnostic("error", "palace index activity",
		append([]any{"action", "index_activity", "outcome", "unavailable", "cause", cause}, args...)...)
}

func loadedIndexRunLocked(store *Store, database, runID string) (indexRun, bool) {
	engine := store.engines[database]
	if engine == nil {
		return indexRun{}, false
	}
	run, ok := engine.IndexRuns[runID]
	return run, ok
}

var _ seam.PalaceIndexActivityReader = (*IndexService)(nil)
