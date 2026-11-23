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
	Cursor    string        `json:"cursor"`
	Action    string        `json:"action"`
	Mode      string        `json:"mode"`
	Filter    string        `json:"filter"`
	Turns     []json.Number `json:"turns"`
	SessionID string        `json:"session_id"`
	Since     string        `json:"since"`
	Until     string        `json:"until"`
	Limit     json.Number   `json:"limit"`
}

func Definition() tools.ToolDefinition {
	return tools.ToolDefinition{
		Name:        "introspect",
		Description: "thinking reads this conversation's recorded reasoning: mode index lists turns (filter matches prompt or reasoning text), mode read returns the turns you name, up to 20 turns and 20000 characters per call; continue with next_cursor as cursor and the same turns. Reasoning the provider redacted shows as a placeholder. logs: mode where reports the log directory, current file, retention and segment count (limit=N also lists the newest N segments); search and tail read them by operation ID or text. The log level defaults to WARN, so INFO and DEBUG lines (including receipts) exist only while the operator has raised the level or enabled debug modules; an empty result at the default does not mean the event did not happen.",
		InputSchema: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["action","mode"],"properties":{"action":{"type":"string","enum":["thinking","logs"]},"mode":{"type":"string","enum":["index","read","where","search","tail"]},"filter":{"type":"string","maxLength":256,"description":"Case-insensitive regular expression filter; ordinary text searches work."},"cursor":{"type":"string","description":"Thinking read only: next_cursor from the previous page; repeat the same turns."},"turns":{"type":"array","items":{"type":"integer","minimum":1}},"session_id":{"type":"string","maxLength":256},"since":{"type":"string","format":"date-time"},"until":{"type":"string","format":"date-time"},"limit":{"type":"integer","minimum":1,"maximum":500,"description":"Maximum lines to return; defaults to 50. For logs where: lists that many newest segments (omit for count only)."}}}`),
	}
}

func Register(registry *tools.Registry, controller *Controller, logs ...LogSource) {
	registry.MustMountFamily(tools.IntrospectFamily, tools.Member{Def: Definition(), Handler: func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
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
		if req.Action == "logs" {
			var source LogSource
			if len(logs) > 0 {
				source = logs[0]
			}
			return runLogs(ctx, req, source)
		}
		if req.Action != "thinking" {
			return tools.ToolResult{}, fmt.Errorf("action must be thinking or logs")
		}
		if req.Since != "" || req.Until != "" || req.Limit != "" {
			return tools.ToolResult{}, fmt.Errorf("thinking does not accept since, until, or limit")
		}
		if controller == nil {
			return tools.ToolResult{}, fmt.Errorf("thinking history sources are unavailable")
		}
		if strings.TrimSpace(req.Mode) == "" {
			return tools.ToolResult{}, fmt.Errorf("thinking requires mode=index or mode=read")
		}
		args := map[string]interface{}{"mode": req.Mode, "filter": req.Filter, "session_id": req.SessionID, "cursor": req.Cursor}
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
	}})
}
