package exec

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

const codeProjectReadBoundaryUnavailable = seam.CodeProjectReadBoundaryUnavailable

func (t *Tool) refuseWindowsProjectExec(ctx context.Context, execution tools.ExecutionContext, cause error) error {
	err := seam.WindowsProjectReadUnavailable(cause.Error())
	log := slog.Default()
	if t.confiner != nil && t.confiner.Log != nil {
		log = t.confiner.Log
	}
	log.WarnContext(ctx, "exec project read boundary refused", "module", "tools.exec",
		"receipt", true, "agent", execution.StandingAgentID, "operation_id", execution.OperationID,
		"tool_call_id", execution.ToolCallID, "tier", seam.PermissionTierProject,
		"mechanism", "none", "cause_type", err.UnderlyingCause.Type, "cause", cause, "error_code", err.Code, "effect", seam.EffectNone)
	return err
}
