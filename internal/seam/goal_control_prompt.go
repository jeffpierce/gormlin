package seam

import "encoding/json"

const (
	HostGoalControlBegin = "GORMLIN_HOST_CONTROL_BEGIN"
	HostGoalControlEnd   = "GORMLIN_HOST_CONTROL_END"
)

// HostGoalControlPrompt renders canonical host facts independently of inbox
// payloads. Historical events describe their original turn, not a new command.
func HostGoalControlPrompt(operationID OpaqueID, events []GoalControlEvent, historical bool) string {
	if len(events) == 0 {
		return ""
	}
	scope := "current_operation"
	if historical {
		scope = "historical_operation"
	}
	raw, _ := json.Marshal(struct {
		Schema      string             `json:"schema"`
		Scope       string             `json:"scope"`
		OperationID OpaqueID           `json:"operation_id"`
		Events      []GoalControlEvent `json:"events"`
	}{"gormlin.host_goal_control.v1", scope, operationID, events})
	return HostGoalControlBegin + "\n" + string(raw) + "\n" + HostGoalControlEnd
}

// WithHostGoalControl projects once, without changing canonical block slices.
// Only our transient tag identifies a prior projection; payload marker text
// cannot remove or replace the host's lifecycle metadata.
func WithHostGoalControl(content Content, operationID OpaqueID, events []GoalControlEvent, historical bool) Content {
	blocks := make([]ContentBlock, 0, len(content.Blocks)+1)
	for _, block := range content.Blocks {
		if !block.HostGoalControlMetadata {
			blocks = append(blocks, block)
		}
	}
	text := HostGoalControlPrompt(operationID, events, historical)
	if text == "" {
		return Content{Blocks: blocks}
	}
	at := hostPromptTail(blocks)
	blocks = append(blocks, ContentBlock{})
	copy(blocks[at+1:], blocks[at:])
	blocks[at] = ContentBlock{Type: ContentBlockText, Text: text,
		HostPromptMetadata: true, HostGoalControlMetadata: true}
	return Content{Blocks: blocks}
}

// hostPromptTail skips typed tool blocks inside host-quoted source regions.
// Those blocks are source payload, not the current operation's real tool tail.
func hostPromptTail(blocks []ContentBlock) int {
	depth := 0
	for i, block := range blocks {
		depth += int(block.HostInboxBoundary)
		if depth == 0 && (block.Type == ContentBlockToolUse || block.Type == ContentBlockToolResult) {
			return i
		}
	}
	return len(blocks)
}
