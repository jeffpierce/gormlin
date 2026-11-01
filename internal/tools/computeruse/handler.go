// Package computeruse exposes the host's single desktop authority to models.
package computeruse

import (
	"context"
	"errors"
	"log/slog"

	desktop "github.com/jeffpierce/gormlin/internal/computeruse"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// Register mounts computer_use. holders is the live configured holder list; the
// handler re-applies the admission decision with it before the desktop runs.
func Register(registry *tools.Registry, authority *desktop.Service, imageObjects *objects.Store, holders func() []string) {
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
		if holders == nil {
			return tools.ToolResult{}, errors.New("computer_use is held by no agent (the holder list is unavailable)")
		}
		if refusal := tools.ComputerUseHolderRefusal(holders(), string(execution.StandingAgentID)); refusal != "" {
			slog.InfoContext(ctx, "computer_use refused at handler", "module", "computeruse", "receipt", true,
				"operation_id", string(execution.OperationID), "tool_call_id", call.ID,
				"agent_id", string(execution.StandingAgentID), "cause", "not_computer_use_holder")
			return tools.ToolResult{}, errors.New(refusal)
		}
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
