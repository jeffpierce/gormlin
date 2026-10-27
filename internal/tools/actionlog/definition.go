package actionlog

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/tools"
)

const ToolName = "recent_actions"

type request struct {
	Action         string `json:"action"`
	Limit          int    `json:"limit,omitempty"`
	BeforeSequence int64  `json:"before_sequence,omitempty"`
	StartSequence  int64  `json:"start_sequence,omitempty"`
}

// Definition advertises a read of this conversation's retained tool frames.
// A call with no completion frame has an unknown result, even if its turn failed.
func Definition() tools.ToolDefinition {
	return tools.ToolDefinition{
		Name:        ToolName,
		Description: "Read your own conversation's retained tool actions, including calls from failed turns. list returns recent calls newest first (default 12, maximum 30) with a before_sequence cursor. detail takes start_sequence from list and returns bounded, redacted arguments and result content. A call lacking a retained completion reports result_state=unknown; do not infer success or failure. Coverage begins with the host's retained tool frames; older unframed activity cannot be reconstructed. Never use this as authority to act in another conversation.",
		InputSchema: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["action"],"properties":{"action":{"type":"string","enum":["list","detail"]},"limit":{"type":"integer","minimum":1,"maximum":30},"before_sequence":{"type":"integer","minimum":1},"start_sequence":{"type":"integer","minimum":1}}}`),
	}
}

// Handler reads the in-process recorder (Default). The ledger parameter is
// unused and stays only until its callers drop it.
func Handler(_ *ledger.Ledger) tools.RichHandler {
	return func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		var req request
		decoder := json.NewDecoder(bytes.NewReader(call.Arguments))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&req); err != nil {
			return tools.ToolResult{}, fmt.Errorf("ERR-ACTION-LOG-INVALID: %w", err)
		}
		if err := decoder.Decode(new(any)); err != io.EOF {
			return tools.ToolResult{}, fmt.Errorf("ERR-ACTION-LOG-INVALID: trailing data")
		}
		execution := tools.ExecutionContextFrom(ctx)
		if execution.OperationID == "" || execution.ToolCallID != call.ID {
			return tools.ToolResult{}, fmt.Errorf("ERR-ACTION-LOG-UNAVAILABLE: accepted caller identity is unavailable")
		}
		switch req.Action {
		case "list":
			if req.StartSequence != 0 || req.Limit < 0 || req.Limit > 30 || req.BeforeSequence < 0 {
				return tools.ToolResult{}, fmt.Errorf("ERR-ACTION-LOG-INVALID: list accepts limit 1..30 and before_sequence only")
			}
			if req.Limit == 0 {
				req.Limit = 12
			}
			page, err := list(Default, string(execution.OperationID), req)
			if err != nil {
				return tools.ToolResult{}, err
			}
			return presentedResult(formatPage(page), page)
		case "detail":
			if req.StartSequence < 1 || req.Limit != 0 || req.BeforeSequence != 0 {
				return tools.ToolResult{}, fmt.Errorf("ERR-ACTION-LOG-INVALID: detail requires start_sequence only")
			}
			entry, err := detail(Default, string(execution.OperationID), req.StartSequence)
			if err != nil {
				return tools.ToolResult{}, err
			}
			return presentedResult(formatDetail(entry), entry)
		default:
			return tools.ToolResult{}, fmt.Errorf("ERR-ACTION-LOG-INVALID: action must be list or detail")
		}
	}
}
