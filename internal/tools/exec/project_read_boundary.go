package exec

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

const codeProjectReadBoundaryUnavailable seam.Code = "ERR-TOOL-PROJECT-READ-BOUNDARY-UNAVAILABLE"

func (t *Tool) refuseWindowsProjectExec(ctx context.Context, execution tools.ExecutionContext) error {
	const cause = "windows_project_read_backend_unavailable"
	err := seam.TypedError{
		Code: codeProjectReadBoundaryUnavailable, Phase: seam.PhaseValidation,
		Retryability: seam.RetryNever, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionNone, Presentation: seam.PresentationPolicyHold,
		Message: "Windows Project access requires a filesystem read allowlist with credential exclusions. No exec backend enforces both.",
		UnderlyingCause: seam.UnderlyingCause{
			Source: "tool.exec", Type: cause,
			Message: "Windows Low integrity limits writes but allows reads outside the Project roots",
		},
	}
	log := slog.Default()
	if t.confiner != nil && t.confiner.Log != nil {
		log = t.confiner.Log
	}
	log.WarnContext(ctx, "exec project read boundary refused", "module", "tools.exec",
		"receipt", true, "agent", execution.StandingAgentID, "operation_id", execution.OperationID,
		"tool_call_id", execution.ToolCallID, "tier", seam.PermissionTierProject,
		"mechanism", "none", "cause", cause, "error_code", err.Code, "effect", seam.EffectNone)
	return err
}
