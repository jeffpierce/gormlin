package askuser

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"

	questions "github.com/jeffpierce/gormlin/internal/askuser"
	"github.com/jeffpierce/gormlin/internal/tools"
)

const ToolName = "ask_user"

func Definition() tools.ToolDefinition {
	return tools.ToolDefinition{Name: ToolName,
		Description: "Ask the operator only when the answer changes your next action. Give 2 to 4 short, nonoverlapping choices, or set freeform_only when no choices exist. The harness always offers Type your own for choice questions. The call pauses without a timeout until selected, typed, dismissed, or interrupted. No choice is preselected. In accessibility mode, bundle related decisions. Do not use a choice as one-step approval for irreversible work.",
		InputSchema: askUserInputSchema(),
	}
}

func askUserInputSchema() json.RawMessage {
	return json.RawMessage(fmt.Sprintf(`{"type":"object","additionalProperties":false,"required":["question","options"],"properties":{"question":{"type":"string","minLength":1,"maxLength":%d},"options":{"type":"array","items":{"type":"object","additionalProperties":false,"required":["label"],"properties":{"label":{"type":"string","minLength":1,"maxLength":%d},"description":{"type":"string","maxLength":%d}}}},"freeform_only":{"type":"boolean","description":"No selectable options are available; collect a typed operator response."},"multiple":{"type":"boolean","description":"Allow selecting more than one choice; false by default."},"suggested_answer":{"type":"string","maxLength":%d,"description":"Optional editable starting text for Type your own; never submitted automatically."}}}`,
		questions.MaxQuestionCharacters, questions.MaxOptionLabelCharacters,
		questions.MaxOptionDescriptionChars, questions.MaxSuggestedAnswerChars))
}

func Handler(service *questions.Service) tools.RichHandler {
	return func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		if service == nil {
			return tools.ToolResult{}, fmt.Errorf("ERR-ASK-USER-UNAVAILABLE: question authority is unavailable")
		}
		var request questions.Request
		decoder := json.NewDecoder(bytes.NewReader(call.Arguments))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&request); err != nil {
			return tools.ToolResult{}, fmt.Errorf("ERR-ASK-USER-INVALID: malformed question: %w", err)
		}
		if err := decoder.Decode(new(any)); err != io.EOF {
			return tools.ToolResult{}, fmt.Errorf("ERR-ASK-USER-INVALID: trailing question data")
		}
		execution := tools.ExecutionContextFrom(ctx)
		if execution.AcceptedOrigin == nil || execution.AcceptedOrigin.Endpoint.PrincipalID == "" ||
			execution.OperationID == "" || execution.ToolCallID != call.ID {
			return tools.ToolResult{}, fmt.Errorf("ERR-ASK-USER-UNAVAILABLE: accepted question identity is unavailable")
		}
		reply, err := service.Wait(ctx, questions.Identity{
			PrincipalID:    execution.AcceptedOrigin.Endpoint.PrincipalID,
			ConversationID: execution.AcceptedOrigin.ConversationID,
			OperationID:    execution.OperationID, ToolCallID: call.ID,
		}, request)
		if err != nil {
			return tools.ToolResult{}, err
		}
		return tools.JSONResult(reply)
	}
}
