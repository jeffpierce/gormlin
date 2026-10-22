package codex

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const hostObjectPrefix = "gormlin-objects://sha256/"

func hostResultNeedsAttachmentHydration(result seam.ToolResult) bool {
	return hostContentNeedsAttachmentHydration(result.Content, 0)
}

func hostContentNeedsAttachmentHydration(content seam.Content, depth int) bool {
	if depth > 16 {
		return false
	}
	for _, block := range content.Blocks {
		if block.Type == seam.ContentBlockImage && block.Size > 0 && hasHostObjectReference(block.URI) {
			return true
		}
		if (block.Type == seam.ContentBlockAudio || block.Type == seam.ContentBlockDocument || block.Type == seam.ContentBlockResource) &&
			block.Size > 0 && hasHostObjectReference(block.URI) {
			return true
		}
		if block.ToolResult != nil && hostContentNeedsAttachmentHydration(block.ToolResult.Content, depth+1) {
			return true
		}
	}
	return false
}

func hasHostObjectReference(uri string) bool {
	return len(uri) > len(hostObjectPrefix) && uri[:len(hostObjectPrefix)] == hostObjectPrefix
}

func hostHydrationCancelCause(ctx context.Context) string {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "operation_deadline_exceeded"
	}
	return "operation_cancelled"
}
