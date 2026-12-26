package palace

import (
	"context"
	"sync"
	"sync/atomic"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type IndexService struct {
	store               *Store
	ctx                 context.Context
	cancel              context.CancelCauseFunc
	mu                  sync.Mutex
	active              map[string]*indexWorkerHandle
	autoActive          map[string]bool
	autoRetry           map[string]*autoEmbedRetry // guarded by mu; auto_embed_retry.go
	autoRetryWarned     string                     // cause warned about in the embedder outage all databases share; guarded by mu
	autoRetryErrored    bool                       // shared give-up report for that same outage; guarded by mu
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
		// global_work counts index runs by state (cmd/gormlin/global_work.go), so every run change moves it too.
		box.sink.Changed(seam.StateTopicGlobalWork, "", 0)
	}
}

type indexWorkerHandle struct {
	runID     string
	attempt   int
	cancel    context.CancelCauseFunc
	stop      *seam.CancelRequest
	preparing *indexPreparation
}

// NewIndexService builds the service and settles what the previous owner left
// behind before it returns (RecoverAtBoot).
func NewIndexService(ctx context.Context, store *Store) *IndexService {
	s := newIndexService(ctx, store)
	s.RecoverAtBoot()
	return s
}

// NewIndexServiceDeferred builds the service without the boot recovery scan, which
// decodes every database file (about 0.45 s on a 10 MB Palace) and is not needed to
// show a chat. Saves already wake automatic embedding; the caller runs
// RecoverAtBoot once the first window is published. Until it has run, index reads
// and commands settle a run whose owner is gone themselves (reconcileMissingOwnerLocked).
func NewIndexServiceDeferred(ctx context.Context, store *Store) *IndexService {
	s := newIndexService(ctx, store)
	s.attachAuto()
	return s
}

func newIndexService(ctx context.Context, store *Store) *IndexService {
	if ctx == nil {
		ctx = context.Background()
	}
	owned, cancel := context.WithCancelCause(ctx)
	return &IndexService{store: store, ctx: owned, cancel: cancel, active: map[string]*indexWorkerHandle{}, autoActive: map[string]bool{}, runtimeErrors: map[string]string{}, unresolvedDatabases: map[string]struct{}{}}
}
func (s *IndexService) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		s.cancel(indexError(seam.CodeCancelled, seam.PhaseCancellation, seam.RetryNever,
			"The Palace index service is shutting down.", seam.HostShutdownCauseType))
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
	key := indexCommandKey(writer, in.CommandID)
	if err := s.reconcileDatabase(in.Database); err != nil {
		return seam.PalaceIndexRun{}, err
	}
	if run, found, err := s.replayIndexStart(ctx, in, key); found || err != nil {
		return run, err
	}
	// The run's identity is its own opaque id, never the caller's command_id:
	// two callers may send one command_id, and derived embed commands key off the RunID.
	runID := string(seam.NewOpaqueID())
	probeCtx, cancelProbe := context.WithCancelCause(ctx)
	stopLifetime := context.AfterFunc(s.ctx, func() { cancelProbe(context.Cause(s.ctx)) })
	defer func() { stopLifetime(); cancelProbe(nil) }()
	if !s.reservePreparation(in, runID, key, cancelProbe) {
		return seam.PalaceIndexRun{}, indexError(seam.CodeCommitConflict, seam.PhaseValidation, seam.RetrySafeAfterBackoff, "Another index run is active for this database.", "index_run_active")
	}
	defer s.wg.Done()
	reserved := true
	defer func() {
		if reserved {
			s.releaseReservation(in.Database, runID)
		}
	}()
	if run, found, err := s.replayIndexStart(ctx, in, key); found || err != nil {
		return run, err
	}
	cfg, profile, err := s.store.configuredEmbeddingProfile(probeCtx)
	if err != nil {
		return seam.PalaceIndexRun{}, err
	}
	if err := memoryContext(probeCtx); err != nil {
		return seam.PalaceIndexRun{}, err
	}
	hold := s.store.lockFor("StartIndex", in.Database)
	engine, err := s.store.readExistingEngineLocked(in.Database)
	if err != nil {
		hold.unlock()
		return seam.PalaceIndexRun{}, indexError(seam.CodeRouteUnavailable, seam.PhaseRouting, seam.RetryExplicitPolicyOnly, "The named Palace database is unavailable.", "snapshot_unavailable")
	}
	if prior, found, err := findIndexStartLocked(engine, in, key); found || err != nil {
		if err != nil {
			hold.unlock()
			return seam.PalaceIndexRun{}, err
		}
		observed := indexRunWire(prior)
		hold.unlock()
		return s.indexStartObservation(in, observed), nil
	}
	for _, existing := range engine.IndexRuns {
		if existing.Database == in.Database && stateIsLive(existing.State) {
			hold.unlock()
			return seam.PalaceIndexRun{}, indexError(seam.CodeCommitConflict, seam.PhaseValidation, seam.RetrySafeAfterBackoff, "Another index run is active for this database.", "index_run_active")
		}
	}
	run := indexRun{RunID: runID, CommandID: in.CommandID, CommandKey: key, Database: in.Database, Archive: string(in.Archive), Mode: string(in.Mode),
		State: indexStateQueued, Revision: 1, Sequence: nextIndexRunSequence(engine), Attempt: 1, Profile: profile, Config: cfg, CreatedAt: indexNow(), UpdatedAt: indexNow(), Targets: map[int64]indexTarget{}, Issues: map[int64]indexIssue{}}
	for id, memory := range engine.Memories {
		if memory != nil && archiveIndexMatch(*memory, string(in.Archive)) && indexTargetEligible(*memory, string(in.Mode), profile) {
			run.Targets[id] = indexTarget{MemoryID: id, UpdatedAt: memory.UpdatedAt.UTC().Format(timeRFC3339Nano)}
		}
	}
	addRepairDimensionProbe(&run, engine, profile)
	run.Total = len(run.Targets)
	run.Pending = run.Total
	c := s.store.shareLocked("index_start", in.Database, engine) // a new run: only the run map is copied
	c.indexRuns()[run.RunID] = run
	if run.Total == 0 {
		run.State = indexStateCompleted
		run.Pending = 0
		run.UpdatedAt = indexNow()
		c.next.IndexRuns[run.RunID] = run
	}
	// Fence Stop against the transition from the live probe to a durable run.
	// Store ownership is acquired first everywhere these locks are combined.
	s.mu.Lock()
	handle := s.active[in.Database]
	if handle == nil || handle.runID != runID || handle.preparing == nil || handle.preparing.stopping || probeCtx.Err() != nil {
		s.mu.Unlock()
		hold.unlock()
		return seam.PalaceIndexRun{}, context.Canceled
	}
	handle.preparing = nil
	s.store.engines[in.Database] = c.next
	if _, err := s.store.saveStateLocked(in.Database, frameKindIndexRun, engine, stateTouch{command: in.CommandID}); err != nil {
		delete(s.store.engines, in.Database)
		s.mu.Unlock()
		hold.unlock()
		return seam.PalaceIndexRun{}, indexError(seam.CodeCommitConflict, seam.PhaseCommit, seam.RetrySafeAfterBackoff, "The index run could not be persisted.", "snapshot_save_failed")
	}
	s.mu.Unlock()
	hold.unlock()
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
	if !s.launch(ctx, in.Database, run.RunID, run.Attempt) {
		return seam.PalaceIndexRun{}, indexError(seam.CodeRouteUnavailable, seam.PhaseReconciliation, seam.RetrySafeNow, "The index start was saved, but its worker could not start. Refresh or retry the same command.", "start_owner_unavailable")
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

// launch runs the worker under s.ctx; its unit is a child of ctx's unit.
func (s *IndexService) launch(ctx context.Context, database, runID string, attempt int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return false
	}
	if handle, exists := s.active[database]; exists && (handle == nil || handle.runID != runID || handle.cancel != nil) {
		return false
	}
	runCtx, cancel := context.WithCancelCause(diag.ContextWithUnit(s.ctx, diag.UnitFrom(ctx)))
	if reserved := s.active[database]; reserved != nil && reserved.stop != nil {
		cancel(*reserved.stop)
	}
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
	key := indexRuntimeKey(database, runID)
	moved := s.runtimeErrors[key] != message
	s.runtimeErrors[key] = message
	s.mu.Unlock()
	if moved {
		s.changed(database)
	}
}
func (s *IndexService) runtimeFailure(database, runID string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.runtimeErrors[indexRuntimeKey(database, runID)]
}
func (s *IndexService) markUnresolvedDatabase(database string) {
	s.mu.Lock()
	_, was := s.unresolvedDatabases[database]
	s.unresolvedDatabases[database] = struct{}{}
	s.mu.Unlock()
	if !was {
		s.changed(database)
	}
}
func (s *IndexService) clearUnresolvedDatabase(database string) {
	s.mu.Lock()
	_, was := s.unresolvedDatabases[database]
	delete(s.unresolvedDatabases, database)
	s.mu.Unlock()
	if was {
		s.changed(database)
	}
}

var _ seam.PalaceIndexService = (*IndexService)(nil)

const timeRFC3339Nano = "2006-01-02T15:04:05.999999999Z07:00"
