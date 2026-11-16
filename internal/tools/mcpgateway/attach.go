package mcpgateway

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// attachParts gives the agent a prompt's or resource's non-text parts the way
// a tool result's media reaches it: the result mapper retains each and
// attaches it (an image the model can see, other bytes as a stored
// attachment). Every part says how it was shown; none is dropped silently.
func attachParts(ctx context.Context, deps Deps, page *seam.MCPContentPage, source string) *tools.ToolResult {
	var content []map[string]any
	var attached []int
	for i := range page.Parts {
		part := &page.Parts[i]
		switch {
		case part.Data != nil && deps.MapResult != nil:
			content, attached = append(content, wireBlock(*part)), append(attached, i)
		case deps.MapResult != nil && page.OffsetBytes > 0:
			part.Shown = "attached to the first page (offset_bytes 0)"
		default:
			part.Shown = "named only: Gormlin cannot attach it here"
		}
	}
	if len(content) == 0 {
		return nil
	}
	envelope, err := json.Marshal(map[string]any{"content": content})
	if err == nil {
		mapped, mapErr := deps.MapResult(ctx, seam.MCPCallResult{Server: page.Server, Tool: source, Generation: page.Generation, Result: envelope})
		if mapErr == nil && mapped.Canonical != nil {
			for _, i := range attached {
				page.Parts[i].Shown = "attached to this result"
			}
			return &mapped
		}
		err = mapErr
	}
	for _, i := range attached {
		page.Parts[i].Shown = "named only: it could not be attached (" + err.Error() + ")"
	}
	return nil
}

// wireBlock writes a part as the MCP content block a tool result would carry.
func wireBlock(part seam.MCPContentPart) map[string]any {
	if part.Kind == "image" || part.Kind == "audio" {
		return map[string]any{"type": part.Kind, "data": part.Data, "mimeType": part.MIMEType}
	}
	return map[string]any{"type": "resource", "resource": map[string]any{"uri": part.URI, "mimeType": part.MIMEType, "blob": part.Data}}
}

// joinAttachments puts the page's own reply first and the attached parts
// after it.
func joinAttachments(reply, mapped tools.ToolResult) tools.ToolResult {
	text := reply.Content
	block := seam.ContentBlock{Type: seam.ContentBlockText, Text: text, Data: json.RawMessage(text)}
	mapped.Canonical.Content.Blocks = append([]seam.ContentBlock{block}, mapped.Canonical.Content.Blocks...)
	mapped.Blocks = append(reply.Blocks, mapped.Blocks...)
	mapped.Content = text + "\n\n" + mapped.Content
	return mapped
}
