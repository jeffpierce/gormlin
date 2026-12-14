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

// A successor workspace whose write failed is written again, as it was meant.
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
	if err := hub.setWorkspace(id, *pending); err != nil {
		return fmt.Errorf("retry rollover workspace %s: %w", id, err)
	}
	attempt.mu.Lock()
	attempt.workspace = nil
	attempt.mu.Unlock()
	return nil
}
