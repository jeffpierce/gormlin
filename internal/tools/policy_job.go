package tools

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// AcceptedJobPolicy is an explicit exec-only capability. The handler must obtain
// parent from JobSourceAuthority before consulting it; process admission repeats
// source qualification. Other tools still use the ordinary Policy decision.
type AcceptedJobPolicy interface {
	DecideJobExecution(context.Context, Origin, Resource, seam.JobParent) Decision
}

func (AllowAllLocal) DecideJobExecution(ctx context.Context, origin Origin, resource Resource, parent seam.JobParent) Decision {
	execution := ExecutionContextFrom(ctx)
	decision := Decision{Allow: true, Reason: "tool policy restrictions removed"}
	slog.InfoContext(ctx, "accepted job policy decision", "module", "tools", "receipt", true,
		"family", "exec", "action", "run", "origin_kind", origin.Kind,
		"operation_id", execution.OperationID, "usage_attempt_id", execution.UsageAttemptID,
		"allow", decision.Allow, "reason", decision.Reason, "code", decision.Code)
	return decision
}

// AcceptedJobControlPolicy grants only retained Jobs operations to a caller
// whose actual accepted operation/tool has been qualified by JobSourceAuthority.
type AcceptedJobControlPolicy interface {
	DecideJobControl(context.Context, Origin, string, Resource, seam.JobControlActor) Decision
}

func (AllowAllLocal) DecideJobControl(ctx context.Context, origin Origin, action string, resource Resource, actor seam.JobControlActor) Decision {
	decision := Decision{Allow: true, Reason: "tool policy restrictions removed"}
	slog.InfoContext(ctx, "accepted job policy decision", "module", "tools", "receipt", true,
		"family", "jobs", "action", action, "origin_kind", origin.Kind,
		"operation_id", actor.OperationID, "tool_call_id", actor.ToolCallID,
		"allow", decision.Allow, "reason", decision.Reason, "code", decision.Code)
	return decision
}
