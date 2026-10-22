package runartifacts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"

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
		var request struct {
			Action string `json:"action"`
			seam.RunArtifactPublishCommand
		}
		decoder := json.NewDecoder(bytes.NewReader(call.Arguments))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&request) != nil || decoder.Decode(&struct{}{}) != io.EOF || request.Action != "publish" ||
			request.RunID == "" || request.Intent == "" || len(request.Files)+len(request.Commits)+len(request.Resources) == 0 {
			return tools.ToolResult{}, refused("Malformed run artifact publication request.")
		}
		execution := tools.ExecutionContextFrom(ctx)
		if execution.OperationID == "" || execution.ToolCallID == "" || execution.ToolCallID != call.ID ||
			execution.AcceptedOrigin == nil || execution.StandingAgentID == "" || execution.ConfigRevision.IsZero() {
			return tools.ToolResult{}, refused("Run artifact publication requires a live tool call from an accepted operation.")
		}
		principal := execution.AcceptedOrigin.Endpoint.PrincipalID
		if principal == "" && execution.AcceptedOrigin.Work != nil {
			principal = execution.AcceptedOrigin.Work.Producer.PrincipalID
		}
		if principal == "" {
			return tools.ToolResult{}, refused("The accepted operation has no qualified principal.")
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

func Register(registry *tools.Registry, publisher Publisher) error {
	if registry == nil {
		return errors.New("runartifacts: tool registry is unavailable")
	}
	registry.RegisterRich(Definition(), Handler(publisher))
	return nil
}
