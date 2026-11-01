// Package permissionask is the tool an agent uses to ask the operator before an
// action it judges dangerous or destructive. It raises the same permission card
// as an operator's Ask rule and returns the operator's decision.
package permissionask

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/jeffpierce/gormlin/internal/toolperm"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// ToolName is the registered tool name; its one action is "ask".
const ToolName = "permission"

// Definition advertises the tool. Tools are allowed by default, so the agent
// decides for itself when an action is risky enough to ask.
func Definition() tools.ToolDefinition {
	return tools.ToolDefinition{Name: ToolName,
		Description: "Ask the operator for permission before an action you judge dangerous or destructive: deleting or overwriting files you did not create, force-pushing or rewriting history, running commands that change anything outside the workspace, spending money, sending messages to other people, or anything that cannot be undone. Tools are allowed by default, so do not ask for routine reads, edits in the workspace, or work the operator already asked for. Name the action as subject (for example fs.delete, exec.run, mcp.remote.<server>.<tool>), the target as scope when it has one (path:<absolute path>, origin:<scheme://host>, mcp_server:<name>, palace_db:<name>), and say in summary what you are about to do and why. The call pauses without a timeout for the operator's answer. The answer is remembered at the level the operator picks (once, this conversation, or always), so ask again only for a different action or target. If allowed is false, do not do the action; the reason says why.",
		InputSchema: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["subject","summary"],"properties":{"subject":{"type":"string","minLength":1,"maxLength":120,"description":"The action you are about to take, as a tool family, family.action, or mcp.remote.<server>.<tool>."},"scope":{"type":"string","maxLength":400,"description":"The target: path:<absolute path>, origin:<scheme://host[:port]>, mcp_server:<name>, palace_db:<name>. Omit when the action has no single target."},"summary":{"type":"string","minLength":1,"maxLength":1000,"description":"What you are about to do and why, in plain words for the operator."}}}`),
	}
}

type input struct {
	Subject string `json:"subject"`
	Scope   string `json:"scope"`
	Summary string `json:"summary"`
}

type output struct {
	Allowed    bool   `json:"allowed"`
	Choice     string `json:"choice,omitempty"`
	Remembered string `json:"remembered,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

// Handler asks through the authority. Register it as an operator-wait tool: the
// call parks the turn while the card is open.
func Handler(authority *toolperm.Authority) tools.RichHandler {
	return func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		if authority == nil {
			return tools.ToolResult{}, fmt.Errorf("ERR-PERMISSION-UNAVAILABLE: the permission authority is unavailable")
		}
		var in input
		decoder := json.NewDecoder(bytes.NewReader(call.Arguments))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&in); err != nil {
			return tools.ToolResult{}, fmt.Errorf("ERR-PERMISSION-INVALID: malformed request: %w", err)
		}
		if err := decoder.Decode(new(any)); err != io.EOF {
			return tools.ToolResult{}, fmt.Errorf("ERR-PERMISSION-INVALID: trailing data after the request")
		}
		if in.Summary == "" {
			return tools.ToolResult{}, fmt.Errorf("ERR-PERMISSION-INVALID: summary is required")
		}
		execution := tools.ExecutionContextFrom(ctx)
		if execution.AcceptedOrigin == nil || execution.OperationID == "" || execution.ToolCallID != call.ID {
			return tools.ToolResult{}, fmt.Errorf("ERR-PERMISSION-UNAVAILABLE: this call has no operator conversation to ask")
		}
		base := toolperm.Request{Agent: string(execution.StandingAgentID),
			ConversationID: string(execution.AcceptedOrigin.ConversationID),
			OperationID:    string(execution.OperationID), ToolCallID: call.ID}
		answer, err := authority.AskForAgent(ctx, base, toolperm.AgentRequest{Subject: in.Subject, Scope: in.Scope, Summary: in.Summary})
		if err != nil {
			return tools.ToolResult{}, err
		}
		return tools.JSONResult(output{Allowed: answer.Allowed, Choice: string(answer.Choice), Remembered: answer.Remembered, Reason: answer.Reason})
	}
}
