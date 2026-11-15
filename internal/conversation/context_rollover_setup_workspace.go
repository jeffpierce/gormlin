package conversation

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func recordRolloverWorkspace(ctx context.Context, id seam.OpaqueID, entry *workspaceEntry) {
	attempt, _ := ctx.Value(rolloverSetupFactKey{}).(*rolloverSetupFactAttempt)
	if attempt == nil {
		return
	}
	attempt.mu.Lock()
	defer attempt.mu.Unlock()
	attempt.workspaceID = id
	if entry == nil {
		attempt.workspace = nil
		return
	}
	copy := *entry
	attempt.workspace = &copy
}

// Retry the original snapshot under the workspace owner's lock. A different
// successor value is an independent edit and must never be overwritten.
func retryRolloverWorkspace(attempt *rolloverSetupFactAttempt) error {
	attempt.mu.Lock()
	id, pending := attempt.workspaceID, attempt.workspace
	if pending != nil {
		copy := *pending
		pending = &copy
	}
	attempt.mu.Unlock()
	if pending == nil {
		return nil
	}
	hub.mu.Lock()
	hs, err := hub.homes()
	if err != nil {
		hub.mu.Unlock()
		return err
	}
	saved := map[string]workspaceEntry{}
	if _, err = hs.Settings.Read(sectionWorkspaces, &saved); err != nil {
		hub.mu.Unlock()
		return err
	}
	current := saved[string(id)]
	if current.Revision != 0 && current != *pending {
		hub.mu.Unlock()
		return admissionConflict("context_rollover_workspace_changed", "The continued conversation's workspace changed during recovery. Review it before retrying.")
	}
	saved[string(id)] = *pending
	err = hs.Settings.Write(sectionWorkspaces, saved)
	hub.mu.Unlock()
	if err != nil {
		return fmt.Errorf("retry rollover workspace %s: %w", id, err)
	}
	attempt.mu.Lock()
	attempt.workspace = nil
	attempt.mu.Unlock()
	return nil
}
