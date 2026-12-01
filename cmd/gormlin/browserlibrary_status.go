package main

import (
	"context"
	"errors"
	"log/slog"
	"sync"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

var errBrowserSessionFenced = errors.New("browser session snapshot is retained for the current close attempt")

// browserPersistenceState is process-local negotiation/observation state, not
// another session authority. libraryStore owns the current queued snapshot.
type browserPersistenceState struct {
	mu                  sync.Mutex
	preparation         *browserClosePreparation
	watching            bool
	finalHome           *browserFinalHomeRestore
	stageApply          browserStageApplyState
	startupPresentation *browserTabRestoreState
	failing             diag.Transition
	reopenSequence      uint64 // guarded by b.mu, solely orders the existing ClosedTabs slice
	lastSaveStatus      string
	lastSaveLatest      uint64
	lastSavePersisted   uint64
	lastSnapshotError   string
}

func (b *browserWiring) sessionSaveFenced() bool {
	b.persistence.mu.Lock()
	defer b.persistence.mu.Unlock()
	return b.persistence.preparation != nil && !b.persistence.preparation.declined
}

func (b *browserWiring) sessionSaveStatus() *seam.BrowserSessionSaveStatus {
	status := &seam.BrowserSessionSaveStatus{State: "unavailable", ErrorCode: "session_persistence_unavailable",
		Message: "Browser session storage is unavailable. Tabs may not be restored after restart."}
	if b.libraryStore == nil {
		return status
	}
	o, _ := b.libraryStore.ObserveSessionSave()
	status.State, status.LatestRevision, status.PersistedRevision = o.State, uint64(o.LatestRevision), uint64(o.PersistedRevision)
	status.Retryable = o.Retryable
	logStateChanged := b.sessionSaveLogStateChanged(status.State, status.LatestRevision, status.PersistedRevision)
	status.ErrorCode, status.Message = "", ""
	switch o.State {
	case "pending", "saving":
		if logStateChanged {
			b.log.Debug("browser session save pending", "module", "browser", "cause", "session_snapshot_pending",
				"latest_revision", status.LatestRevision, "persisted_revision", status.PersistedRevision)
		}
	case "failed":
		status.ErrorCode = "session_save_failed"
		status.Message = "Browser session changes were not saved. A restart may restore the older session."
	case "unavailable":
		status.ErrorCode = "session_persistence_unavailable"
		status.Message = "Browser session storage is unavailable. Tabs may not be restored after restart."
	}
	b.persistence.mu.Lock()
	prepared := b.persistence.preparation
	frozen := prepared != nil && !prepared.declined
	b.persistence.mu.Unlock()
	if frozen {
		capture, _ := prepared.Observe()
		cause := ""
		if capture.Error != nil {
			cause = capture.Error.Error()
			status.State, status.ErrorCode, status.Retryable = "failed", "session_snapshot_queue_failed", true
		}
		if b.sessionSnapshotErrorChanged(cause) && cause != "" {
			b.log.Info("browser restart snapshot queue failed", "module", "browser", "receipt", true, "cause", cause)
		}
	}
	return status
}

func (b *browserWiring) sessionSaveLogStateChanged(state string, latest, persisted uint64) bool {
	b.persistence.mu.Lock()
	defer b.persistence.mu.Unlock()
	changed := b.persistence.lastSaveStatus != state || b.persistence.lastSaveLatest != latest || b.persistence.lastSavePersisted != persisted
	b.persistence.lastSaveStatus, b.persistence.lastSaveLatest, b.persistence.lastSavePersisted = state, latest, persisted
	return changed
}

func (b *browserWiring) sessionSnapshotErrorChanged(cause string) bool {
	b.persistence.mu.Lock()
	defer b.persistence.mu.Unlock()
	changed := b.persistence.lastSnapshotError != cause
	b.persistence.lastSnapshotError = cause
	return changed
}

func (b *browserWiring) startSessionPersistence(ctx context.Context) {
	b.persistence.mu.Lock()
	if b.persistence.watching || b.libraryStore == nil {
		b.persistence.mu.Unlock()
		return
	}
	b.persistence.watching = true
	b.persistence.mu.Unlock()
	retired := b.browserRetirementSignal()
	b.startBrowserSettlement(func() {
		for {
			select {
			case <-retired:
				return
			default:
			}
			o, changed := b.libraryStore.ObserveSessionSave()
			if o.Error != nil {
				b.persistence.failing.Fail(b.log, slog.LevelError, "save", "", "browser session layout save failed",
					"module", "browser", "latest_revision", o.LatestRevision, "persisted_revision", o.PersistedRevision,
					"effect", "browser_session_not_saved_tabs_may_not_restore")
			} else if o.State == "saved" && o.LatestRevision == o.PersistedRevision {
				b.persistence.failing.Recover(b.log, "save", "browser session durable save recovered", "module", "browser")
			}
			b.mu.Lock()
			b.observation.Revision++
			b.mu.Unlock()
			b.postState()
			select {
			case <-retired:
				return
			case <-ctx.Done():
				return
			case <-changed:
			}
		}
	})
}
