package palace

import (
	"context"
	"sync"
	"sync/atomic"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type IndexService struct {
	store               *Store
	ctx                 context.Context
	cancel              context.CancelFunc
	mu                  sync.Mutex
	active              map[string]*indexWorkerHandle
	autoActive          map[string]bool
	runtimeErrors       map[string]string
	unresolvedDatabases map[string]struct{}
	closed              bool
	wg                  sync.WaitGroup
	sink                atomic.Pointer[indexSinkBox]
}
type indexSinkBox struct{ sink seam.StateChangeSink }
// SetStateChangeSink gives the service the sink index run changes are pushed through.
func (s *IndexService) SetStateChangeSink(sink seam.StateChangeSink) {
	s.sink.Store(&indexSinkBox{sink: sink})
}

// changed reports that an index run of this database was saved. Every run save but the boot-time owner-loss
// reconcile passes one of four call sites; the reconcile runs before any page exists.
func (s *IndexService) changed(database string) {
	if box := s.sink.Load(); box != nil && box.sink != nil {
		box.sink.Changed(seam.StateTopicPalaceIndex, database, 0)
	}
}

type indexWorkerHandle struct {
	runID     string
	attempt   int
	cancel    context.CancelFunc
	preparing *indexPreparation
}
func NewIndexService(ctx context.Context, store *Store) *IndexService {
	if ctx == nil {
		ctx = context.Background()
	}
	owned, cancel := context.WithCancel(ctx)
	s := &IndexService{store: store, ctx: owned, cancel: cancel, active: map[string]*indexWorkerHandle{}, autoActive: map[string]bool{}, runtimeErrors: map[string]string{}, unresolvedDatabases: map[string]struct{}{}}
	s.reconcileOwnerLoss()
	s.resumeInterrupted()
	s.registerAuto()
	return s
}
func (s *IndexService) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		s.cancel()
		for _, handle := range s.active {
			if handle != nil && handle.cancel != nil {
				handle.cancel()
			}
		}
	}
	s.mu.Unlock()
	s.wg.Wait()
	s.detachAuto()
	return nil
}
func (s *IndexService) StartIndex(ctx context.Context, in seam.PalaceIndexStart) (seam.PalaceIndexRun, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	in, err := normalizeIndexStart(in)
	if err != nil {
		return seam.PalaceIndexRun{}, indexError(seam.CodeProtocolUnqualified, seam.PhaseValidation, seam.RetryNever, "The index start request is invalid.", err.Error())
	}
	if err := memoryContext(ctx); err != nil {
		return seam.PalaceIndexRun{}, err
	}
	if s == nil || s.store == nil {
		return seam.PalaceIndexRun{}, indexError(seam.CodeRouteUnavailable, seam.PhaseRouting, seam.RetryExplicitPolicyOnly, "The Palace index service is unavailable.", "store_unavailable")
	}
	writer := s.store.writerStamp(ctx, "StartIndex")
	if err := s.reconcileDatabase(in.Database); err != nil {
		return seam.PalaceIndexRun{}, err
	}
	if run, found, err := s.replayIndexStart(ctx, in); found || err != nil {
		return run, err
	}
	runID := in.CommandID
	probeCtx, cancelProbe := context.WithCancel(ctx)
	stopLifetime := context.AfterFunc(s.ctx, cancelProbe)
	defer func() { stopLifetime(); cancelProbe() }()
	if !s.reservePreparation(in, runID, cancelProbe) {
		return seam.PalaceIndexRun{}, indexError(seam.CodeCommitConflict, seam.PhaseValidation, seam.RetryReconcileFirst, "Another index run is active for this database.", "index_run_active")
	}
	defer s.wg.Done()
	reserved := true
	defer func() {
		if reserved {
			s.releaseReservation(in.Database, runID)
		}
	}()
	if run, found, err := s.replayIndexStart(ctx, in); found || err != nil {
		return run, err
	}
	cfg, profile, err := s.store.captureIndexProfile(probeCtx)
	if err != nil {
		return seam.PalaceIndexRun{}, err
	}
	if err := memoryContext(probeCtx); err != nil {
		return seam.PalaceIndexRun{}, err
	}
	s.store.mu.Lock()
	engine, err := s.store.readExistingEngineLocked(in.Database)
	if err != nil {
		s.store.mu.Unlock()
		return seam.PalaceIndexRun{}, indexError(seam.CodeRouteUnavailable, seam.PhaseRouting, seam.RetryExplicitPolicyOnly, "The named Palace database is unavailable.", "snapshot_unavailable")
	}
	if prior, found, err := findIndexStartLocked(engine, in); found || err != nil {
		if err != nil {
			s.store.mu.Unlock()
			return seam.PalaceIndexRun{}, err
		}
		observed := indexRunWire(prior)
		s.store.mu.Unlock()
		return s.indexStartObservation(in, observed), nil
	}
	for _, existing := range engine.IndexRuns {
		if existing.Database == in.Database && stateIsLive(existing.State) {
			s.store.mu.Unlock()
			return seam.PalaceIndexRun{}, indexError(seam.CodeCommitConflict, seam.PhaseValidation, seam.RetryReconcileFirst, "Another index run is active for this database.", "index_run_active")
		}
	}
	run := indexRun{RunID: runID, CommandID: in.CommandID, Database: in.Database, Archive: string(in.Archive), Mode: string(in.Mode),
		State: indexStateQueued, Revision: 1, Attempt: 1, Profile: profile, Config: cfg, CreatedAt: indexNow(), UpdatedAt: indexNow(), Targets: map[int64]indexTarget{}, Issues: map[int64]indexIssue{}}
	for id, memory := range engine.Memories {
		if memory != nil && archiveIndexMatch(*memory, string(in.Archive)) && indexTargetEligible(*memory, string(in.Mode), profile) {
			run.Targets[id] = indexTarget{MemoryID: id, UpdatedAt: memory.UpdatedAt.UTC().Format(timeRFC3339Nano)}
		}
	}
	run.Total = len(run.Targets)
	run.Pending = run.Total
	candidate := cloneSnapshot(engine)
	candidate.IndexRuns[run.RunID] = run
	if run.Total == 0 {
		run.State = indexStateCompleted
		run.Pending = 0
		run.UpdatedAt = indexNow()
		candidate.IndexRuns[run.RunID] = run
	}
	// Fence Stop against the transition from the live probe to a durable run.
	// Store ownership is acquired first everywhere these locks are combined.
	s.mu.Lock()
	handle := s.active[in.Database]
	if handle == nil || handle.runID != runID || handle.preparing == nil || handle.preparing.stopping || probeCtx.Err() != nil {
		s.mu.Unlock()
		s.store.mu.Unlock()
		return seam.PalaceIndexRun{}, context.Canceled
	}
	handle.preparing = nil
	s.store.engines[in.Database] = candidate
	if err := s.store.saveSnapshotLocked(in.Database); err != nil {
		delete(s.store.engines, in.Database)
		s.mu.Unlock()
		s.store.mu.Unlock()
		return seam.PalaceIndexRun{}, indexError(seam.CodeCommitConflict, seam.PhaseCommit, seam.RetryReconcileFirst, "The index run could not be persisted.", "snapshot_save_failed")
	}
	s.mu.Unlock()
	s.store.mu.Unlock()
	s.changed(in.Database)
	s.store.semanticDiagnostic("info", "palace index maintenance", "module", "palace", "receipt", true,
		"action", "index_start", "command_id", in.CommandID, "run_id", run.RunID,
		"writer_kind", writer.Kind, "principal", receiptPrincipal(writer), "operation_id", writer.OperationID,
		"database", in.Database, "config_revision", profile.ConfigRevision, "model", profile.Model,
		"model_digest", profile.ModelDigest, "target_count", run.Total, "outcome", "queued")
	if run.Total == 0 {
		reserved = false
		s.releaseReservation(in.Database, run.RunID)
		return indexRunWire(run), nil
	}
	if !s.launch(in.Database, run.RunID, run.Attempt) {
		return seam.PalaceIndexRun{}, indexError(seam.CodeRouteUnavailable, seam.PhaseReconciliation, seam.RetryReconcileFirst, "The index start was saved, but its worker could not start. Refresh or retry the same command.", "start_owner_unavailable")
	}
	reserved = false
	return indexRunWire(run), nil
}
func (s *IndexService) reserve(database, runID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return false
	}
	if _, exists := s.active[database]; exists {
		return false
	}
	s.active[database] = &indexWorkerHandle{runID: runID}
	return true
}
func (s *IndexService) launch(database, runID string, attempt int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return false
	}
	if handle, exists := s.active[database]; exists && (handle == nil || handle.runID != runID || handle.cancel != nil) {
		return false
	}
	runCtx, cancel := context.WithCancel(s.ctx)
	handle := &indexWorkerHandle{runID: runID, attempt: attempt, cancel: cancel}
	s.active[database] = handle
	s.wg.Add(1)
	go s.runWorker(runCtx, database, runID, handle)
	return true
}
func (s *IndexService) releaseReservation(database, runID string) {
	s.settlePreparationOnRelease(database, runID)
	s.mu.Lock()
	handle, ok := s.active[database]
	released := false
	if ok && handle != nil && handle.runID == runID && handle.cancel == nil {
		delete(s.active, database)
		released = true
	}
	s.mu.Unlock()
	if released {
		s.changed(database)
	}
	s.wakeAuto(database)
}
func indexRuntimeKey(database, runID string) string { return database + "\x00" + runID }
func (s *IndexService) markRuntimeFailure(database, runID, message string) {
	s.mu.Lock()
	s.runtimeErrors[indexRuntimeKey(database, runID)] = message
	s.mu.Unlock()
}
func (s *IndexService) runtimeFailure(database, runID string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.runtimeErrors[indexRuntimeKey(database, runID)]
}
func (s *IndexService) markUnresolvedDatabase(database string) {
	s.mu.Lock()
	s.unresolvedDatabases[database] = struct{}{}
	s.mu.Unlock()
}
func (s *IndexService) clearUnresolvedDatabase(database string) {
	s.mu.Lock()
	delete(s.unresolvedDatabases, database)
	s.mu.Unlock()
}
func (s *IndexService) reconcileOwnerLoss() {
	if s == nil || s.store == nil {
		return
	}
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	for database := range s.store.catalog {
		engine, err := s.store.readExistingEngineLocked(database)
		if err != nil {
			s.markUnresolvedDatabase(database)
			continue
		}
		changed := false
		candidate := cloneSnapshot(engine)
		for id, run := range candidate.IndexRuns {
			if !stateIsLive(run.State) {
				continue
			}
			markIndexOwnerLost(&run)
			run.Revision++
			run.CurrentMemoryID = 0
			candidate.IndexRuns[id] = run
			changed = true
		}
		if changed {
			s.store.engines[database] = candidate
			saveErr := s.store.saveSnapshotLocked(database)
			if saveErr != nil {
				delete(s.store.engines, database)
				s.markUnresolvedDatabase(database)
				s.store.semanticDiagnostic("error", "palace index maintenance", "module", "palace", "receipt", true, "action", "index", "database", database, "outcome", "owner_loss_reconcile_failed", "cause", "snapshot_save_failed")
			} else {
				s.clearUnresolvedDatabase(database)
				s.store.semanticDiagnostic("info", "palace index maintenance", "module", "palace", "receipt", true, "action", "index", "database", database, "outcome", "owner_loss_reconciled", "cause", "owner_unavailable")
			}
		} else {
			s.clearUnresolvedDatabase(database)
		}
	}
}

var _ seam.PalaceIndexService = (*IndexService)(nil)

const timeRFC3339Nano = "2006-01-02T15:04:05.999999999Z07:00"
