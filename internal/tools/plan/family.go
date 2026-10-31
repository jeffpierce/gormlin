// Package plan registers the plan and todo agent tools. Both write transcript
// facts through internal/plan; neither touches anything outside the conversation.
package plan

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/jeffpierce/gormlin/internal/plan"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

const (
	PlanToolName = "plan"
	TodoToolName = "todo"
)

func PlanDefinition() tools.ToolDefinition {
	return tools.ToolDefinition{Name: PlanToolName,
		Description: fmt.Sprintf("Plan mode only. Submit your plan as markdown text (at most %d characters) for the operator to approve, edit or reject before you act. Calling this ends your turn: stop and wait. The operator's decision arrives as your next message. Do not call it outside Plan mode.", plan.MaxPlanChars),
		InputSchema: json.RawMessage(fmt.Sprintf(`{"type":"object","additionalProperties":false,"required":["plan"],"properties":{"plan":{"type":"string","minLength":1,"maxLength":%d,"description":"The plan, as markdown."}}}`, plan.MaxPlanChars)),
	}
}

func TodoDefinition() tools.ToolDefinition {
	return tools.ToolDefinition{Name: TodoToolName,
		Description: fmt.Sprintf("Replace this conversation's whole todo list; the operator sees it as a checklist while items remain. Send the complete list every time: at most %d items, each text at most %d characters, status pending, in_progress or done. An empty list clears it.", plan.MaxTodoItems, plan.MaxTodoItemChars),
		InputSchema: json.RawMessage(fmt.Sprintf(`{"type":"object","additionalProperties":false,"required":["items"],"properties":{"items":{"type":"array","maxItems":%d,"items":{"type":"object","additionalProperties":false,"required":["text","status"],"properties":{"text":{"type":"string","minLength":1,"maxLength":%d},"status":{"type":"string","enum":["pending","in_progress","done"]}}}}}}`, plan.MaxTodoItems, plan.MaxTodoItemChars)),
	}
}

func decode(raw json.RawMessage, into any) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(into); err != nil {
		return err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return fmt.Errorf("trailing data after the arguments")
	}
	return nil
}

func conversationOf(ctx context.Context, call tools.ToolCall) (string, tools.ExecutionContext, error) {
	execution := tools.ExecutionContextFrom(ctx)
	if execution.AcceptedOrigin == nil || execution.AcceptedOrigin.ConversationID == "" {
		return "", execution, fmt.Errorf("ERR-PLAN-UNAVAILABLE: the accepted conversation identity is unavailable")
	}
	return string(execution.AcceptedOrigin.ConversationID), execution, nil
}

func PlanHandler(service *plan.Service) tools.RichHandler {
	return func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		conversationID, execution, err := conversationOf(ctx, call)
		if err != nil {
			return tools.ToolResult{}, err
		}
		if execution.PermissionTier.Tier != seam.PermissionTierPlan {
			return tools.ToolResult{}, fmt.Errorf("ERR-PLAN-NOT-IN-PLAN-MODE: this conversation is in the %q tier; the plan tool is only for Plan mode", execution.PermissionTier.Tier)
		}
		var args struct {
			Plan string `json:"plan"`
		}
		if err := decode(call.Arguments, &args); err != nil {
			return tools.ToolResult{}, fmt.Errorf("ERR-PLAN-INVALID: malformed plan call: %w", err)
		}
		if err := service.Propose(ctx, conversationID, call.ID, args.Plan); err != nil {
			return tools.ToolResult{}, fmt.Errorf("ERR-PLAN-INVALID: %w", err)
		}
		result := tools.TextResult("Plan shown to the operator for approval. Your turn ends here: stop and wait. Their decision arrives as the next message.")
		result.EndTurn = true
		return result, nil
	}
}

func TodoHandler(service *plan.Service) tools.RichHandler {
	return func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		conversationID, _, err := conversationOf(ctx, call)
		if err != nil {
			return tools.ToolResult{}, err
		}
		var args struct {
			Items []plan.TodoItem `json:"items"`
		}
		if err := decode(call.Arguments, &args); err != nil {
			return tools.ToolResult{}, fmt.Errorf("ERR-TODO-INVALID: malformed todo call: %w", err)
		}
		if err := service.SetTodo(ctx, conversationID, "agent_tool", args.Items); err != nil {
			return tools.ToolResult{}, fmt.Errorf("ERR-TODO-INVALID: %w", err)
		}
		return tools.TextResult(fmt.Sprintf("Todo list replaced: %d items.", len(args.Items))), nil
	}
}

// Register adds both tools to the registry.
func Register(registry *tools.Registry, service *plan.Service) {
	registry.RegisterRich(PlanDefinition(), PlanHandler(service))
	registry.RegisterRich(TodoDefinition(), TodoHandler(service))
}
