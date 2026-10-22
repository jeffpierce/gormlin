package mcpresult

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RetainText stores a complete textual tool result through the same immutable
// object path used by MCP mapping, so callers can page it with Mapper.Read.
func (m Mapper) RetainText(ctx context.Context, text string) (seam.ToolResultArtifactRef, error) {
	return m.put(ctx, []byte(text), "text/plain")
}
