package seam

import "encoding/json"

const (
	HostGoalControlBegin = "GORMLIN_HOST_CONTROL_BEGIN"
	HostGoalControlEnd   = "GORMLIN_HOST_CONTROL_END"
)

// HostGoalControlPrompt renders canonical host facts independently of inbox
// payloads. Historical events describe their original turn, not a new command.
func HostGoalControlPrompt(operationID OpaqueID, events []GoalControlEvent, _ bool) string {
	if len(events) == 0 {
		return ""
	}
	raw, _ := json.Marshal(struct {
		Schema      string             `json:"schema"`
		OperationID OpaqueID           `json:"operation_id"`
		Events      []GoalControlEvent `json:"events"`
	}{"gormlin.host_goal_control.v1", operationID, events})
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

// hostPromptTail returns the index of the first typed tool block, which starts
// the current operation's tool tail, or len(blocks) when there is none.
func hostPromptTail(blocks []ContentBlock) int {
	for i, block := range blocks {
		if block.Type == ContentBlockToolUse || block.Type == ContentBlockToolResult {
			return i
		}
	}
	return len(blocks)
}

// SentGoalControlCount counts the immutable batches already in the prefix.
func SentGoalControlCount(appends []HostPromptAppend) int {
	n := 0
	for _, a := range appends {
		n += a.GoalControlCount
	}
	return n
}
