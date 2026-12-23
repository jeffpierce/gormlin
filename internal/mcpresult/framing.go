package mcpresult

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/untrustedcontent"
)

func frameJSON(source string, raw json.RawMessage) (json.RawMessage, untrustedcontent.Frame, error) {
	content, counts, err := untrustedcontent.SanitizeJSONValues(raw)
	if err != nil {
		return nil, untrustedcontent.Frame{}, err
	}
	frame, err := untrustedcontent.Markers(source, counts)
	if err != nil {
		return nil, untrustedcontent.Frame{}, err
	}
	frame.Text = frame.Wrap(string(content))
	return content, frame, nil
}

func frameBlock(source string, block seam.ContentBlock) (seam.ContentBlock, []untrustedcontent.Frame, error) {
	frames := make([]untrustedcontent.Frame, 0, 2)
	if block.Text != "" {
		text, err := untrustedcontent.Text(source+".text", block.Text)
		if err != nil {
			return seam.ContentBlock{}, nil, err
		}
		block.Text = text.Text
		frames = append(frames, text)
	}

	if len(block.Data) > 0 {
		if json.Valid(block.Data) {
			encoded, metadata, err := frameJSON(source+".metadata", block.Data)
			if err != nil {
				return seam.ContentBlock{}, nil, err
			}
			block.Data = encoded
			frames = append(frames, metadata)
		}
	}
	block.MediaType = sanitizeField(block.MediaType)
	block.Filename = sanitizeField(block.Filename)
	block.URI = sanitizeField(block.URI)
	return block, frames, nil
}

func sanitizeField(value string) string {
	safe, _ := untrustedcontent.Sanitize(value)
	return safe
}

func recordFrames(ctx context.Context, call seam.MCPCallResult, frames ...untrustedcontent.Frame) {
	execution := tools.ExecutionContextFrom(ctx)
	operationID := string(execution.OperationID)
	source := fmt.Sprintf("mcp.%s.%s", call.Server, call.Tool)
	untrustedcontent.Receipt(ctx, "mcp.result", operationID, source, "frame", "remote MCP result is untrusted", frames...)
}
