package fs

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/tools"
)

// boundedReadPath checks what an fs read handler is about to open against the
// call's Project-tier read boundary and returns the resolved path to open.
// With no boundary (any other tier) path is returned unchanged. The tier gate
// already checked the call's argument; this catches what only the handler
// sees: a list pattern's own folder, a link a search walks into, and a link
// changed after the gate looked.
func boundedReadPath(ctx context.Context, action, path string) (string, error) {
	boundary := tools.ReadBoundaryFrom(ctx)
	if boundary == nil {
		return path, nil
	}
	verdict := boundary.Check(path)
	if verdict.Allowed {
		return verdict.Path, nil
	}
	slog.InfoContext(ctx, "fs read refused by the project read boundary", append([]any{"module", fsModule, "action", action,
		"operation_id", string(tools.ExecutionContextFrom(ctx).OperationID), "decision", "refused", "receipt", true}, verdict.Attrs()...)...)
	return "", newToolError(CodeDenied, "fs "+action+" is refused: "+verdict.Reason, nil)
}
