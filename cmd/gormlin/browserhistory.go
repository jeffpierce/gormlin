package main

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/bridge"
	browserlibrary "github.com/jeffpierce/gormlin/internal/browser/library"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func initialHistoryStatus(saved browserlibrary.Snapshot, hasStore bool) seam.BrowserHistoryStatus {
	status := seam.BrowserHistoryStatus{Revision: 1, ReceiptID: string(seam.NewOpaqueID())}
	if !hasStore {
		status.ReadError = "history_read_failed"
	} else if saved.HistoryReadError != nil {
		status.ReadError = "history_read_failed"
	} else {
		now := time.Now().UTC()
		status.LastLoadedAt = &now
	}
	return status
}

func mergeBrowserHistory(saved, current []seam.BrowserHistoryEntry) []seam.BrowserHistoryEntry {
	byID := make(map[string]seam.BrowserHistoryEntry, len(saved)+len(current))
	for _, entry := range saved {
		byID[entry.ID] = entry
	}
	for _, entry := range current {
		byID[entry.ID] = entry
	}
	merged := make([]seam.BrowserHistoryEntry, 0, len(byID))
	for _, entry := range byID {
		merged = append(merged, entry)
	}
	sort.Slice(merged, func(i, j int) bool {
		if merged[i].ObservedAt.Equal(merged[j].ObservedAt) {
			return merged[i].ID < merged[j].ID
		}
		return merged[i].ObservedAt.Before(merged[j].ObservedAt)
	})
	return merged
}

// Caller holds librarySaveMu; native observations can still append under mu.
func (b *browserWiring) saveHistory(ctx context.Context, entries []seam.BrowserHistoryEntry) error {
	started := time.Now()
	err := b.libraryStore.SaveHistory(ctx, entries)
	b.mu.Lock()
	b.historyStatus.Revision++
	if !b.historyStatus.Loading {
		b.historyStatus.ReceiptID = string(seam.NewOpaqueID())
	}
	b.historyStatus.WriteError = ""
	if err != nil {
		b.historyStatus.WriteError = "history_write_failed"
	}
	b.mu.Unlock()
	b.logHistoryOutcome("save", started, err)
	b.postState()
	return err
}

func (b *browserWiring) controlHistory(ctx context.Context, cmd bridge.BrowserControlEvent, result bridge.BrowserControlResult) bridge.BrowserControlResult {
	e := b.ownerEndpoint
	if e.EndpointID == "" || cmd.Endpoint.EndpointID != e.EndpointID || cmd.Endpoint.Generation != e.Generation ||
		cmd.Endpoint.PrincipalID != e.PrincipalID || cmd.Endpoint.HostID != e.HostID {
		result.Outcome, result.ErrorCode = "rejected", "history_endpoint_mismatch"
		return result
	}
	// Serialize the read/merge/write with session captures. Native callbacks only
	// need mu to append; those observations win the merge after the read finishes.
	if !b.librarySaveMu.TryLock() {
		result.Outcome, result.ErrorCode = "rejected", "history_retry_busy"
		return result
	}
	defer b.librarySaveMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	started := time.Now()
	b.mu.Lock()
	b.historyStatus.Loading = true
	b.historyStatus.Revision++
	b.historyStatus.ReceiptID = string(seam.NewOpaqueID())
	b.mu.Unlock()
	b.postState()
	entries, readErr := b.libraryStore.LoadHistory(ctx)
	b.mu.Lock()
	if readErr == nil {
		now := time.Now().UTC()
		b.history = mergeBrowserHistory(entries, b.history)
		b.historyStatus.LastLoadedAt = &now
		b.historyStatus.ReadError = ""
	} else {
		b.historyStatus.ReadError = "history_read_failed"
	}
	b.historyStatus.Revision++
	current := append([]seam.BrowserHistoryEntry(nil), b.history...)
	b.mu.Unlock()
	b.logHistoryOutcome("load", started, readErr)
	writeErr := b.saveHistory(ctx, current)
	b.mu.Lock()
	b.historyStatus.Loading = false
	b.historyStatus.Revision++
	b.populateLibraryLocked(&result)
	b.mu.Unlock()
	result.Outcome = "observed"
	if readErr != nil || writeErr != nil {
		result.Outcome, result.ErrorCode = "rejected", "history_retry_failed"
	}
	b.postState()
	return result
}

func (b *browserWiring) logHistoryOutcome(action string, started time.Time, err error) {
	b.mu.Lock()
	status, target, generation := b.historyStatus, b.targetID, b.generation
	b.mu.Unlock()
	var revision seam.ConfigRevision
	if b.configRevision != nil {
		revision = b.configRevision()
	}
	fields := []any{"module", "browser", "receipt", true, "action", action, "receipt_id", status.ReceiptID,
		"target_id", target, "generation", generation, "configuration_revision", revision,
		"history_revision", status.Revision, "duration_ms", time.Since(started).Milliseconds(),
		"read_error", status.ReadError, "write_error", status.WriteError}
	if err != nil {
		// Parse errors can contain stored values. Keep arbitrary history bodies out
		// of logs while preserving failure type and the precise operation/category.
		fields = append(fields, "error_type", fmt.Sprintf("%T", err))
		var storageErr *browserlibrary.HistoryError
		if errors.As(err, &storageErr) {
			fields = append(fields, "storage_step", storageErr.Stage, "cause_type", fmt.Sprintf("%T", storageErr.Cause))
		}
		if errors.Is(err, context.DeadlineExceeded) {
			fields = append(fields, "cause", "deadline_exceeded")
		} else if errors.Is(err, context.Canceled) {
			fields = append(fields, "cause", "cancelled")
		}
		b.log.Warn("browser history operation failed", fields...)
	} else if action == "save" && !status.Loading {
		b.log.Debug("browser history operation observed", fields...)
	} else {
		b.log.Info("browser history operation observed", fields...)
	}
}
