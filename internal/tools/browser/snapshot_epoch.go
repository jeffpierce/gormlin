package browser

import (
	"context"
	"errors"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/browser/readsnap"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// maxFreshRereads is how many times a fresh read walks again when its tab was
// invalidated (navigated or closed) between the walk and the store insert.
const maxFreshRereads = 1

// rereadAfterInvalidation is the decision after a fresh read's Put. A Put the
// store refused because the owner was invalidated after the read captured its
// epoch (readsnap epoch.go) means the walk may have read the old document:
// the read walks once more (true). A second refusal returns the typed
// cursor_stale refusal, with the INFO this call owes.
func rereadAfterInvalidation(ctx context.Context, action, kind, owner string, err error, rereads *int) (bool, *Error) {
	var refusal *readsnap.Error
	if !errors.As(err, &refusal) || refusal.Code != readsnap.CodeCursorStale {
		return false, nil
	}
	execution := tools.ExecutionContextFrom(ctx)
	if *rereads < maxFreshRereads {
		*rereads++
		slog.DebugContext(ctx, "browser read re-walking: tab invalidated during the read", "module", FamilyModule,
			"action", action, "kind", kind, "owner", owner, "reason", refusal.Reason, "rereads", *rereads,
			"operation_id", execution.OperationID, "tool_call_id", execution.ToolCallID)
		return true, nil
	}
	slog.InfoContext(ctx, "browser read refused: tab invalidated during the read", "module", FamilyModule,
		"action", action, "kind", kind, "owner", owner, "code", readsnap.CodeCursorStale, "reason", refusal.Reason,
		"rereads", *rereads, "operation_id", execution.OperationID, "tool_call_id", execution.ToolCallID)
	return false, newError(CodeCursorStale, action, "cursor_stale ("+refusal.Reason+"): the tab navigated or closed "+
		"while this read was being stored, again after one re-read; read again without a cursor once the page settles", err)
}
