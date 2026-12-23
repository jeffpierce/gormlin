package contextplan

import (
	"encoding/json"
	"slices"

	"github.com/jeffpierce/gormlin/internal/jsonsame"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// resultOnce changes only the summary projection, never transcript or dispatch bytes.
func resultOnce(b seam.ContentBlock) seam.ContentBlock {
	if b.Type != seam.ContentBlockToolResult || b.ToolResult == nil {
		return b
	}
	result := *b.ToolResult
	result.Content.Blocks = slices.Clone(result.Content.Blocks)
	for i, part := range result.Content.Blocks {
		if part.Type != seam.ContentBlockText || part.Text == "" {
			continue
		}
		if repeatsJSON(part.Text, part.Data) {
			result.Content.Blocks[i].Data = nil
		}
		if repeatsJSON(part.Text, result.StructuredContent) {
			result.StructuredContent = nil
		}
	}
	b.ToolResult = &result
	return b
}

func repeatsJSON(text string, raw json.RawMessage) bool {
	return len(raw) > 0 && jsonsame.Same([]byte(text), raw)
}
