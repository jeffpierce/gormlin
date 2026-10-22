package codex

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// appendExtraRecoveryItem lets crash recovery adopt turns containing Codex's
// own file edits, searches, image views and sub-agent calls, projected the
// same way the live stream records them. Items that carry no response
// content (plans, compaction markers, review-mode markers) are accepted
// without adding blocks. Host dynamic tool calls stay unsupported: their
// canonical results belong to the host, not to the provider's history.
func appendExtraRecoveryItem(blocks *[]seam.ContentBlock, item map[string]json.RawMessage, kind, id string, toolIndex *int) bool {
	switch kind {
	case "plan", "contextCompaction", "subAgentActivity", "enteredReviewMode", "exitedReviewMode", "hookPrompt":
		return true
	}
	if !extraNativeKind(kind) {
		return false
	}
	projection, err := projectExtraNative(item, nativeProjection{kind: kind, id: id}, *toolIndex, true)
	if err != nil {
		return false
	}
	*toolIndex++
	call, result := projection.call, projection.result
	*blocks = append(*blocks,
		seam.ContentBlock{Type: seam.ContentBlockToolUse, ToolCall: &call},
		seam.ContentBlock{Type: seam.ContentBlockToolResult, ToolResult: &result},
	)
	return true
}
