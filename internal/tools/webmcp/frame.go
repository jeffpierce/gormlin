package webmcp

import (
	"bytes"
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/untrustedcontent"
)

// frameResult marshals value, removes unsafe invisible characters from every
// string in it and wraps it in an untrusted-content frame: names, descriptions,
// schemas, results and errors in it were all written by a page. source is
// "webmcp.<action>".
func frameResult(ctx context.Context, source string, value any, isError bool) (tools.ToolResult, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(value); err != nil {
		return tools.ToolResult{}, err
	}
	sanitized, counts, err := untrustedcontent.SanitizeJSONValues(bytes.TrimSuffix(buf.Bytes(), []byte("\n")))
	if err != nil {
		return tools.ToolResult{}, err
	}
	frame, err := untrustedcontent.Markers(source, counts)
	if err != nil {
		return tools.ToolResult{}, err
	}
	frame.Text = frame.Wrap(string(sanitized))
	untrustedcontent.Receipt(ctx, "tools.webmcp", string(tools.ExecutionContextFrom(ctx).OperationID), source, "frame", "webmcp output is untrusted", frame)
	return tools.ToolResult{
		Content: frame.Text,
		Blocks:  []tools.Block{{Type: tools.BlockTypeJSON, Text: frame.Text, Data: sanitized}},
		IsError: isError,
	}, nil
}

// plainResult renders a host-authored body (no page text) as JSON.
func plainResult(value any, isError bool) (tools.ToolResult, error) {
	text, err := tools.MarshalResult(value)
	if err != nil {
		return tools.ToolResult{}, err
	}
	return tools.ToolResult{
		Content: text,
		Blocks:  []tools.Block{{Type: tools.BlockTypeJSON, Text: text, Data: []byte(text)}},
		IsError: isError,
	}, nil
}
