package runartifacts

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/workspace"
)

type Publisher interface {
	PublishRunArtifacts(context.Context, seam.RunArtifactCaller, seam.RunArtifactPublishCommand) (seam.RunArtifactPublication, error)
}

func Handler(publisher Publisher) tools.RichHandler {
	return func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		if publisher == nil {
			return tools.ToolResult{}, refused("Run artifact authority is unavailable.")
		}
		if len(call.Arguments) > 64<<10 {
			return tools.ToolResult{}, refused("Run artifact request exceeds its bound.")
		}
		request, rejection := decodePublishRequest(call.Arguments)
		if rejection != "" {
			slog.Warn("run_artifacts request rejected", "module", "jobs", "component", "run_artifacts_tool",
				"tool_call_id", call.ID, "decision", "invalid_publication_request", "reason", rejection)
			return tools.ToolResult{}, refused(rejection)
		}
		execution := tools.ExecutionContextFrom(ctx)
		if execution.OperationID == "" || execution.ToolCallID == "" || execution.ToolCallID != call.ID ||
			execution.AcceptedOrigin == nil || execution.StandingAgentID == "" || execution.ConfigRevision.IsZero() {
			return tools.ToolResult{}, refused("Run artifact publication requires a live tool call from an accepted operation.")
		}
		if request.RunID == "" {
			work := execution.AcceptedOrigin.Work
			if execution.AcceptedOrigin.Kind != "work" || work == nil || work.Producer.Kind != seam.DAGRunWorkProducerKind || work.Producer.ResourceID == "" {
				return tools.ToolResult{}, refused("run_id is required unless the accepted caller is a DAG worker.")
			}
			request.RunID = work.Producer.ResourceID
			slog.InfoContext(ctx, "run_artifacts inferred run from accepted DAG worker", "module", "jobs", "run_id", request.RunID, "operation_id", execution.OperationID, "cause", "accepted_dag_worker_origin", "receipt", true)
		}
		principal := execution.AcceptedOrigin.Endpoint.PrincipalID
		if principal == "" && execution.AcceptedOrigin.Work != nil {
			principal = execution.AcceptedOrigin.Work.Producer.PrincipalID
		}
		root, ok := workspace.PinnedRoot(ctx)
		if !ok {
			return tools.ToolResult{}, refused("The accepted operation has no pinned workspace.")
		}
		caller := seam.RunArtifactCaller{Endpoint: execution.AcceptedOrigin.Endpoint,
			RunID: request.RunID, PrincipalID: principal,
			OperationID: execution.OperationID, ToolCallID: execution.ToolCallID,
			StandingAgentID: execution.StandingAgentID, ConfigRevision: execution.ConfigRevision,
			Origin: *execution.AcceptedOrigin, Workspace: &seam.DAGRunWorkspace{Selection: seam.AcceptedWorkspace{Path: root.Path, Source: root.Source}}}
		publication, err := publisher.PublishRunArtifacts(ctx, caller, request.RunArtifactPublishCommand)
		if err != nil {
			return tools.ToolResult{}, err
		}
		encoded, err := json.Marshal(publication)
		if err != nil {
			return tools.ToolResult{}, err
		}
		return tools.TextResult(string(encoded)), nil
	}
}

func refused(message string) error {
	return seam.TypedError{Code: "ERR-RUN-ARTIFACT-INVALID", Phase: seam.PhaseValidation,
		Retryability: seam.RetryNever, Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone,
		Presentation: seam.PresentationUserAction, Message: message,
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/tools/runartifacts", Type: "publication_request"}}
}
