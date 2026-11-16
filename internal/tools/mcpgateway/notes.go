package mcpgateway

import (
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// appendHostNotes adds the host's own lines about a call (never the server's
// content) after the server's mapped result.
func appendHostNotes(result *tools.ToolResult, notes []string) {
	for _, note := range notes {
		result.Blocks = append(result.Blocks, tools.Block{Type: tools.BlockTypeText, Text: note})
		if result.Content != "" {
			result.Content += "\n\n"
		}
		result.Content += note
		if result.Canonical != nil {
			result.Canonical.Content.Blocks = append(result.Canonical.Content.Blocks, seam.ContentBlock{Type: seam.ContentBlockText, Text: note})
		}
	}
}
