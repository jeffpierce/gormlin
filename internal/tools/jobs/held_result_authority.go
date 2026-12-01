package jobs

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func heldResultToolAuthority(ctx context.Context, action string) error {
	execution := tools.ExecutionContextFrom(ctx)
	provenance, cause := tools.PrimeMutationAuthority(ctx)
	allowed := cause == "" && provenance != "tool_face"
	slog.InfoContext(ctx, "held job result tool authority checked",
		"module", "tools.jobs", "operation_id", execution.OperationID,
		"tool_call_id", execution.ToolCallID, "standing_agent_id", execution.StandingAgentID,
		"action", action, "provenance", provenance, "cause", cause, "allowed", allowed)
	if allowed {
		return nil
	}
	if cause == "" {
		cause = "tool_face_is_not_an_accepted_turn"
	}
	return seam.TypedError{Code: seam.CodeJobDenied, Message: "Only Prime or an agent with full authority from its own turn may review held job results.",
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/tools/jobs", Type: cause}}
}
