package mcpclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func (m *Manager) Call(ctx context.Context, name, tool string, arguments json.RawMessage) (seam.MCPCallResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if len(arguments) == 0 {
		arguments = json.RawMessage(`{}`)
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(arguments, &object); err != nil || object == nil {
		return seam.MCPCallResult{}, errors.New("MCP tool arguments must be a JSON object")
	}
	s, err := m.acquire(name)
	if err != nil {
		return seam.MCPCallResult{}, err
	}
	defer s.release()
	if s.hidden[tool] {
		m.log.Warn("mcp client call refused: tool hidden by configuration", "module", "mcp.client", "server", name, "tool", tool, "generation", s.generation, "decision", "refuse_hidden_tool")
		return seam.MCPCallResult{}, errHiddenTool
	}
	if tool == "" {
		return seam.MCPCallResult{}, errors.New("MCP tool name is required")
	}
	callCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(s.ctx, cancel)
	defer stop()
	callID := uuid.NewString()
	started := time.Now()
	execution := tools.ExecutionContextFrom(ctx)
	logCallStart(m.log, s, name, tool, callID, execution)
	// The call is tracked before it is sent: a request the server makes of
	// Gormlin while serving it belongs to this call's conversation.
	tracked := s.requests.calls.begin(callCtx, execution)
	defer s.requests.calls.end(tracked)
	s.requests.announceForCall(tracked)
	outcome := s.callWithInputRounds(callCtx, tracked, tool, arguments)
	typedErr := outcome.typedErr
	authRequired := isAuthenticationError(typedErr)
	if authRequired {
		m.markAuthenticationRequired(name, s)
		operationID := execution.OperationID
		if operationID == "" {
			operationID = seam.NewOpaqueID()
		}
		m.log.Info("mcp client authentication required", "module", "mcp.client", "operation_id", operationID,
			"server", name, "generation", s.generation, "decision_point", "authorization",
			"decision", "auth_required", "cause", "http_401_or_403")
		typedErr = errors.New(authRequiredMessage)
	}
	if outcome.err != nil {
		logCallEnd(m.log, s, name, tool, callID, execution, started, "failed", outcome.cause, "input_rounds", outcome.rounds)
		return seam.MCPCallResult{}, outcome.err
	}
	if !outcome.captured {
		if typedErr != nil {
			cause := callFailureCause(callCtx, typedErr)
			logCallEnd(m.log, s, name, tool, callID, execution, started, "failed", cause, "input_rounds", outcome.rounds)
			if authRequired {
				return seam.MCPCallResult{}, errors.New(authRequiredMessage)
			}
			return seam.MCPCallResult{}, fmt.Errorf("MCP call failed: %s", cause)
		}
		logCallEnd(m.log, s, name, tool, callID, execution, started, "failed", "uncorrelated_response", "input_rounds", outcome.rounds)
		return seam.MCPCallResult{}, errors.New("MCP call response was not correlated")
	}
	raw := outcome.raw
	if err := validateCompleteResult(raw); err != nil {
		logCallEnd(m.log, s, name, tool, callID, execution, started, "failed", "incomplete_result", "input_rounds", outcome.rounds)
		return seam.MCPCallResult{}, err
	}
	result, cause := "ok", ""
	var remote struct {
		IsError bool `json:"isError"`
	}
	_ = json.Unmarshal(raw, &remote)
	if remote.IsError {
		result, cause = "remote_error", "remote_is_error"
	} else if typedErr != nil {
		result, cause = "raw_result_recovered", "typed_result_rejected"
	}
	logCallEnd(m.log, s, name, tool, callID, execution, started, result, cause, "input_rounds", outcome.rounds)
	return seam.MCPCallResult{Server: name, Tool: tool, Generation: s.generation, Result: raw}, nil
}

// validateCompleteResult checks the final result of a call. A result asking
// for input never reaches it: callWithInputRounds answers those and resends.
func validateCompleteResult(raw json.RawMessage) error {
	var result struct {
		Content    json.RawMessage `json:"content"`
		Structured json.RawMessage `json:"structuredContent"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return errors.New("MCP call returned a malformed result")
	}
	if len(result.Content) == 0 || string(result.Content) == "null" {
		if len(result.Structured) == 0 || string(result.Structured) == "null" {
			return errors.New("MCP call returned an incomplete result")
		}
	}
	return nil
}
