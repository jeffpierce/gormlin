// Package plan registers the plan agent tool. It writes a transcript fact
// through internal/plan and touches nothing outside the conversation; the
// operator's approval is what creates a goal from the plan.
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

const PlanToolName = "plan"

func PlanDefinition() tools.ToolDefinition {
	return tools.ToolDefinition{Name: PlanToolName,
		Description: fmt.Sprintf("Plan mode only. Submit your plan for the operator to approve, edit or reject before you act: a one-line objective (at most %d characters), the plan as markdown (at most %d characters) and the ordered step list (1 to %d steps, each at most %d characters). Declare the steps yourself; they are never parsed out of the markdown. When the operator approves, Gormlin creates one goal from this plan whose steps are this conversation's todo list; you then mark them with jobs goal_progress. Calling this ends your turn: stop and wait. The operator's decision arrives as your next message. Do not call it outside Plan mode.",
			plan.MaxObjectiveChars, plan.MaxPlanChars, seam.MaxGoalSteps, seam.MaxGoalStepChars),
		InputSchema: json.RawMessage(fmt.Sprintf(`{"type":"object","additionalProperties":false,"required":["objective","plan","steps"],"properties":{"objective":{"type":"string","minLength":1,"maxLength":%d,"description":"One line: what this plan achieves."},"plan":{"type":"string","minLength":1,"maxLength":%d,"description":"The plan, as markdown."},"steps":{"type":"array","minItems":1,"maxItems":%d,"description":"The ordered checklist that becomes the goal's steps.","items":{"type":"object","additionalProperties":false,"required":["text"],"properties":{"text":{"type":"string","minLength":1,"maxLength":%d},"status":{"type":"string","enum":["pending","in_progress","done"],"description":"Defaults to pending."}}}}}}`,
			plan.MaxObjectiveChars, plan.MaxPlanChars, seam.MaxGoalSteps, seam.MaxGoalStepChars)),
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
			Objective string          `json:"objective"`
			Plan      string          `json:"plan"`
			Steps     []seam.GoalStep `json:"steps"`
		}
		if err := decode(call.Arguments, &args); err != nil {
			return tools.ToolResult{}, fmt.Errorf("ERR-PLAN-INVALID: malformed plan call: %w", err)
		}
		if err := service.Propose(ctx, conversationID, call.ID, args.Objective, args.Plan, args.Steps); err != nil {
			return tools.ToolResult{}, fmt.Errorf("ERR-PLAN-INVALID: %w", err)
		}
		result := tools.TextResult("Plan shown to the operator for approval. Your turn ends here: stop and wait. Their decision arrives as the next message.")
		result.EndTurn = true
		return result, nil
	}
}

// Register adds the plan tool to the registry.
func Register(registry *tools.Registry, service *plan.Service) {
	registry.RegisterRich(PlanDefinition(), PlanHandler(service))
}
