// Package daghold connects a provider's question to its exact durable DAG attempt.
package daghold

import (
	"bytes"
	"context"
	"encoding/json"
	"io"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func Definition() tools.ToolDefinition {
	return tools.ToolDefinition{Name: "dag_hold", Description: "Pause this Jobs worker for a ruling it cannot make itself. Give the question and the evidence, and optionally a proposed resolution. The call waits and returns the ruling to this attempt; do not continue the disputed work until it does. Jobs workers only.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"question":{"type":"string","description":"The decision needed before continuing."},"evidence":{"type":"string","description":"Relevant facts or contradiction, without secrets."},"proposal":{"type":"object","properties":{"summary":{"type":"string"},"resolution":{"type":"string","description":"Suggested instruction for the human to approve or replace."}},"required":["summary","resolution"],"additionalProperties":false}},"required":["question"],"additionalProperties":false}`)}
}

func Handler(control seam.DAGWorkerHolds) tools.RichHandler {
	return func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		if control == nil {
			return tools.ToolResult{}, refused("Worker hold authority is unavailable.")
		}
		if len(call.Arguments) > 32<<10 {
			return tools.ToolResult{}, refused("The worker hold request is too large.")
		}
		var request seam.DAGHoldRequest
		decoder := json.NewDecoder(bytes.NewReader(call.Arguments))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&request) != nil || decoder.Decode(&struct{}{}) != io.EOF {
			return tools.ToolResult{}, refused("Malformed worker hold request.")
		}
		execution := tools.ExecutionContextFrom(ctx)
		if execution.OperationID == "" || execution.ToolCallID == "" || execution.ToolCallID != call.ID || execution.AcceptedOrigin == nil || execution.AcceptedOrigin.Work == nil {
			return tools.ToolResult{}, refused("Only an accepted Jobs system worker can request an operator hold.")
		}
		reply, err := control.WaitForRuling(ctx, seam.DAGWorkerIdentity{
			OperationID: execution.OperationID, ToolCallID: execution.ToolCallID,
			StandingAgentID: execution.StandingAgentID, ConfigRevision: execution.ConfigRevision,
			Origin: *execution.AcceptedOrigin,
		}, request)
		if err != nil {
			return tools.ToolResult{}, err
		}
		encoded, err := json.Marshal(reply)
		if err != nil {
			return tools.ToolResult{}, err
		}
		return tools.TextResult(string(encoded)), nil
	}
}

func refused(message string) error {
	return seam.TypedError{Code: seam.CodeDAGInvalid, Phase: seam.PhaseValidation,
		Retryability: seam.RetryNever, Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone,
		Presentation: seam.PresentationUserAction, Message: message,
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/tools/daghold", Type: "hold_request"}}
}
