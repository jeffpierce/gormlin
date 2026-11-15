package main

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/bridge"
)

func persistenceAction(action string) bool {
	return action == "retry_session_save" || action == "retry_secure_cookie_save"
}

func (b *browserWiring) controlPersistence(ctx context.Context, cmd bridge.BrowserControlEvent, result bridge.BrowserControlResult) bridge.BrowserControlResult {
	result.Outcome = "rejected"
	if cmd.Action == "retry_session_save" {
		if b.libraryStore == nil {
			result.ErrorCode = "session_persistence_unavailable"
		} else {
			o, _ := b.libraryStore.ObserveSessionSave()
			if cmd.SessionSaveRevision == nil || *cmd.SessionSaveRevision != uint64(o.LatestRevision) {
				result.ErrorCode = "stale_session_save"
			} else {
				b.persistence.mu.Lock()
				prepared := b.persistence.preparation
				frozen := prepared != nil && !prepared.declined
				b.persistence.mu.Unlock()
				var err error
				if frozen {
					b.librarySaveMu.Lock()
					err = b.retryPreparedSession(prepared)
					b.librarySaveMu.Unlock()
				} else {
					err = b.libraryStore.RetrySessionSave()
				}
				if err != nil {
					result.ErrorCode = "session_save_retry_failed"
				} else {
					result.Outcome = "accepted"
				}
			}
		}
	} else if cmd.Action == "retry_secure_cookie_save" {
		if err := b.retrySecureCookieSave(ctx, cmd.SecureSessionGeneration); err != nil {
			result.ErrorCode = "secure_save_retry_refused"
		} else {
			result.Outcome = "accepted"
		}
	}
	b.mu.Lock()
	b.populateLibraryLocked(&result)
	b.mu.Unlock()
	b.postState()
	return result
}
