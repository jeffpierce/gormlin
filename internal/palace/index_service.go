package palace

import (
	"context"
	"sync"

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
}

type indexWorkerHandle struct {
	runID   string
	attempt int
	cancel  context.CancelFunc
}

func NewIndexService(ctx context.Context, store *Store) *IndexService {
	if ctx == nil {
		ctx = context.Background()
	}
	owned, cancel := context.WithCancel(ctx)
	s := &IndexService{store: store, ctx: owned, cancel: cancel, active: map[string]*indexWorkerHandle{}, autoActive: map[string]bool{}, runtimeErrors: map[string]string{}, unresolvedDatabases: map[string]struct{}{}}
	s.reconcileOwnerLoss()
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
	digest := indexStartDigest(in)
	if s == nil || s.store == nil {
		return seam.PalaceIndexRun{}, indexError(seam.CodeRouteUnavailable, seam.PhaseRouting, seam.RetryExplicitPolicyOnly, "The Palace index service is unavailable.", "store_unavailable")
	}
	writer := s.store.writerStamp(ctx, "StartIndex")
	if err := s.reconcileDatabase(in.Database); err != nil {
		return seam.PalaceIndexRun{}, err
	}
	if replay, run, err := s.readStartReceipt(in, digest, writer); err != nil {
		return seam.PalaceIndexRun{}, err
	} else if replay {
		return run, nil
	}
	// The run's identity is its own opaque id, never the caller's command_id:
	// two principals may use one command_id, and derived embed commands key
	// off the RunID.
	runID := string(seam.NewOpaqueID())
	if !s.reserve(in.Database, runID) {
		return seam.PalaceIndexRun{}, indexError(seam.CodeCommitConflict, seam.PhaseValidation, seam.RetryReconcileFirst, "Another index run is active for this database.", "index_run_active")
	}
	reserved := true
	defer func() {
		if reserved {
			s.releaseReservation(in.Database, runID)
		}
	}()
	probeCtx, cancelProbe := context.WithCancel(ctx)
	stopLifetime := context.AfterFunc(s.ctx, cancelProbe)
	defer func() { stopLifetime(); cancelProbe() }()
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
	if _, found := lookupReceipt(engine.IndexReceipts, writer, in.CommandID, indexReceiptWriter); found != receiptMiss {
		// A concurrent identical start landed between the first read and here;
		// answer from the receipt path rather than start a second run.
		s.store.mu.Unlock()
		_, run, err := s.readStartReceipt(in, digest, writer)
		if err != nil {
			return seam.PalaceIndexRun{}, err
		}
		return run, nil
	}
	for _, existing := range engine.IndexRuns {
		if existing.Database == in.Database && stateIsLive(existing.State) {
			s.store.mu.Unlock()
			return seam.PalaceIndexRun{}, indexError(seam.CodeCommitConflict, seam.PhaseValidation, seam.RetryReconcileFirst, "Another index run is active for this database.", "index_run_active")
		}
	}
	run := indexRun{RunID: runID, CommandID: in.CommandID, RequestDigest: digest, Database: in.Database, Archive: in.Archive, Mode: in.Mode,
		State: indexStateQueued, Revision: 1, Attempt: 1, Profile: profile, Config: cfg, CreatedAt: indexNow(), UpdatedAt: indexNow(), Targets: map[int64]indexTarget{}, Issues: map[int64]indexIssue{}}
	for id, memory := range engine.Memories {
		if memory != nil && archiveIndexMatch(*memory, in.Archive) && indexTargetEligible(*memory, in.Mode, profile) {
			run.Targets[id] = indexTarget{MemoryID: id, UpdatedAt: memory.UpdatedAt.UTC().Format(timeRFC3339Nano)}
		}
	}
	run.Total = len(run.Targets)
	run.Pending = run.Total
	candidate := cloneSnapshot(engine)
	candidate.IndexRuns[run.RunID] = run
	receipt := indexCommandReceipt{CommandID: in.CommandID, RequestDigest: digest, Database: in.Database, RunID: run.RunID, Action: "start", SavedAt: indexNow(), Writer: stampPtr(writer)}
	candidate.IndexReceipts[receiptKeyFor(receipt.Writer, in.CommandID)] = receipt
	if run.Total == 0 {
		run.State = indexStateCompleted
		run.Pending = 0
		run.UpdatedAt = indexNow()
		candidate.IndexRuns[run.RunID] = run
	}
	s.store.engines[in.Database] = candidate
	if err := s.store.saveSnapshotLocked(in.Database); err != nil {
		s.store.engines[in.Database] = engine
		s.store.mu.Unlock()
		return seam.PalaceIndexRun{}, indexError(seam.CodeCommitConflict, seam.PhaseCommit, seam.RetryReconcileFirst, "The index run could not be persisted.", "snapshot_save_failed")
	}
	s.store.mu.Unlock()
	s.store.semanticDiagnostic("info", "palace index maintenance", "module", "palace", "receipt", true,
		"action", "index_start", "command_id", in.CommandID, "request_digest", digest, "run_id", run.RunID,
		"writer_kind", writer.Kind, "principal", receiptPrincipal(writer), "operation_id", writer.OperationID,
		"database", in.Database, "config_revision", profile.ConfigRevision, "model", profile.Model,
		"model_digest", profile.ModelDigest, "target_count", run.Total, "outcome", "queued")
	if run.Total == 0 {
		reserved = false
		s.releaseReservation(in.Database, run.RunID)
		return indexRunWire(run), nil
	}
	if !s.launch(in.Database, run.RunID, run.Attempt) {
		return seam.PalaceIndexRun{}, indexError(seam.CodeCommitConflict, seam.PhaseValidation, seam.RetryReconcileFirst, "The index owner is closing.", "service_closing")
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
	s.mu.Lock()
	handle, ok := s.active[database]
	if ok && handle != nil && handle.runID == runID && handle.cancel == nil {
		delete(s.active, database)
	}
	s.mu.Unlock()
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
			run.State, run.UpdatedAt, run.LastError = indexStateInterrupted, indexNow(), "The previous index owner ended before this run settled."
			run.Revision++
			run.CurrentMemoryID = 0
			candidate.IndexRuns[id] = run
			changed = true
		}
		if changed {
			s.store.engines[database] = candidate
			saveErr := s.store.saveSnapshotLocked(database)
			if saveErr != nil {
				s.store.engines[database] = engine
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
