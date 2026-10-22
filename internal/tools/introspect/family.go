package introspect

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/jeffpierce/gormlin/internal/tools"
)

type familyRequest struct {
	Action    string        `json:"action"`
	Mode      string        `json:"mode"`
	Filter    string        `json:"filter"`
	Turns     []json.Number `json:"turns"`
	SessionID string        `json:"session_id"`
}

func Definition() tools.ToolDefinition {
	return tools.ToolDefinition{
		Name:        "introspect",
		Description: "Inspect Gormlin's local runtime. thinking indexes or reads only the calling conversation's provider-recorded reasoning. Index can filter by prompt or reasoning text. Read only the turns you need; responses are capped at 20 turns and 20000 runes. Provider-redacted blocks remain placeholders.",
		InputSchema: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["action","mode"],"properties":{"action":{"type":"string","enum":["thinking"]},"mode":{"type":"string","enum":["index","read"]},"filter":{"type":"string","maxLength":256},"turns":{"type":"array","items":{"type":"integer","minimum":1}},"session_id":{"type":"string","maxLength":256}}}`),
	}
}

func Register(registry *tools.Registry, controller *Controller) {
	registry.RegisterRich(Definition(), func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		var req familyRequest
		decoder := json.NewDecoder(bytes.NewReader(call.Arguments))
		decoder.DisallowUnknownFields()
		decoder.UseNumber()
		if err := decoder.Decode(&req); err != nil {
			return tools.ToolResult{}, fmt.Errorf("invalid introspect arguments: %w", err)
		}
		if err := decoder.Decode(new(any)); err != io.EOF {
			return tools.ToolResult{}, fmt.Errorf("invalid introspect arguments: trailing data")
		}
		if req.Action != "thinking" {
			return tools.ToolResult{}, fmt.Errorf("action must be thinking")
		}
		if controller == nil {
			return tools.ToolResult{}, fmt.Errorf("thinking history sources are unavailable")
		}
		if strings.TrimSpace(req.Mode) == "" {
			return tools.ToolResult{}, fmt.Errorf("thinking requires mode=index or mode=read")
		}
		args := map[string]interface{}{"mode": req.Mode, "filter": req.Filter, "session_id": req.SessionID}
		if len(req.Turns) > 0 {
			turns := make([]interface{}, 0, len(req.Turns))
			for _, value := range req.Turns {
				n, err := strconv.ParseInt(string(value), 10, 64)
				if err != nil || n < 1 || int64(int(n)) != n {
					return tools.ToolResult{}, fmt.Errorf("turns entries must be positive integers")
				}
				turns = append(turns, n)
			}
			args["turns"] = turns
		}
		result, err := controller.Thinking(ctx, args)
		if err != nil {
			return tools.ToolResult{}, err
		}
		body, err := json.Marshal(result)
		if err != nil {
			return tools.ToolResult{}, fmt.Errorf("encode introspect result: %w", err)
		}
		return tools.ToolResult{Content: string(body)}, nil
	})
}
