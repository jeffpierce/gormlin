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
	SessionID string        `json:"session_id"` // Accepted as an unused field in the shared schema.
	Since     string        `json:"since"`
	Until     string        `json:"until"`
	Limit     json.Number   `json:"limit"`
}

func Definition() tools.ToolDefinition {
	return tools.ToolDefinition{
		Name:        "introspect",
		Description: "thinking reads the calling conversation's recorded reasoning. Mode index lists turns (filter matches prompt or reasoning text). Mode read returns the turns you name, up to 20 turns and 20000 characters per call. Continue with next_cursor as cursor and the same turns. A well-formed cursor whose history fingerprint differs restarts at the first page. Reasoning the provider redacted shows as a placeholder. For logs, mode where reports location, retention and segment count (limit=N also lists the newest N segments). Mode search filters by operation ID or text (a case-insensitive regular expression; plain words and IDs are fastest). It reads the newest files first, skips whole files outside since/until, and stops at the line limit or after 30 seconds, so a narrow since/until makes it fast. Every search and tail answer carries a coverage block (segments scanned/skipped, bytes_read, elapsed_ms, complete, and stopped_by limit|deadline|cancel when it did not read everything) and a note saying what was not read; an answer with complete=false may be missing older matches. Mode tail reads the newest lines, stopping once it has them. Secrets in returned lines are masked. The log level defaults to WARN, so INFO and DEBUG lines (including receipts) exist only while the operator has raised the level or enabled debug modules; an empty result at the default does not mean the event did not happen.",
		InputSchema: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["action","mode"],"properties":{"action":{"type":"string","enum":["thinking","logs"]},"mode":{"type":"string","enum":["index","read","where","search","tail"]},"filter":{"type":"string","maxLength":256,"description":"Text for thinking index; case-insensitive regular expression for logs search."},"cursor":{"type":"string","description":"Thinking read only. Pass next_cursor from the previous page and repeat the same turns."},"turns":{"type":"array","items":{"type":"integer","minimum":1},"description":"Thinking read only. Turn numbers from index."},"session_id":{"type":"string","maxLength":256,"description":"Ignored. The host supplies the calling conversation."},"since":{"type":"string","format":"date-time","description":"Logs search only. Inclusive lower timestamp bound; files that ended before it are skipped unread."},"until":{"type":"string","format":"date-time","description":"Logs search only. Inclusive upper timestamp bound; files that began after it are skipped unread."},"limit":{"type":"integer","minimum":1,"maximum":500,"description":"Logs search and tail: maximum lines, default 50. Logs where: list this many newest segments (omit for count only)."}}}`),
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
		if controller == nil {
			return tools.ToolResult{}, fmt.Errorf("thinking history sources are unavailable")
		}
		if strings.TrimSpace(req.Mode) == "" {
			return tools.ToolResult{}, fmt.Errorf("thinking requires mode=index or mode=read")
		}
		args := map[string]interface{}{"mode": req.Mode, "filter": req.Filter, "cursor": req.Cursor}
		if strings.EqualFold(strings.TrimSpace(req.Mode), "read") && len(req.Turns) > 0 {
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
