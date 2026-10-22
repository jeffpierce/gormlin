// Package computeruse exposes the host's single desktop authority to models.
package computeruse

import (
	"context"
	"errors"

	desktop "github.com/jeffpierce/gormlin/internal/computeruse"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func Register(registry *tools.Registry, authority *desktop.Service, imageObjects *objects.Store) {
	if !authority.Status().Supported {
		return
	}
	registry.RegisterRich(Definition(), func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		if len(call.Arguments) > 1<<20 {
			return tools.ToolResult{}, errors.New("computer_use arguments exceed 1MiB")
		}
		request, err := decodeRequest(call.Arguments)
		if err != nil {
			return tools.ToolResult{}, errors.New("invalid computer_use arguments")
		}
		execution := tools.ExecutionContextFrom(ctx)
		owner := desktop.Owner{OperationID: string(execution.OperationID), AgentID: string(execution.StandingAgentID), TraceID: call.ID, ConfigRevision: execution.ConfigRevision.String()}
		if execution.LatestHumanInput != nil {
			owner.HumanInput = func() string { return string(execution.LatestHumanInput()) }
			owner.HumanInputID = owner.HumanInput()
		}
		if execution.AcceptedOrigin != nil {
			owner.ConversationID = string(execution.AcceptedOrigin.ConversationID)
		}
		if request.Action == "batch" {
			return runBatch(ctx, authority, owner, execution.OperationDone, call.ID, request, imageObjects)
		}
		if err := validateSingleRequest(request); err != nil {
			return tools.ToolResult{}, errors.New("invalid computer_use arguments")
		}
		return runSingle(ctx, authority, owner, execution.OperationDone, call.ID, request, imageObjects)
	})
}
