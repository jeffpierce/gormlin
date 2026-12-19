package actionlog

import (
	"encoding/json"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// maxRedactedSource is how much of one plain-text block is read to make its
// held view: far more than the view shows, so a redaction that shortens the
// text still leaves enough to fill it.
const maxRedactedSource = 8 * maxDetailBytes

// heldResult is a completed call's result as recent_action_detail shows it:
// redacted, and at most maxDetailBytes. The recorder holds up to 2,000 frames
// for each of 64 conversations, so it never keeps a tool's whole output.
type heldResult struct {
	isError   bool
	content   []contentPreview
	truncated bool
}

// holdEvent returns what the recorder keeps of one frame: the parts a listing
// or a detail can show. The tool's whole output is in the transcript.
func holdEvent(event seam.StreamEvent) (seam.StreamEvent, *heldResult) {
	held := seam.StreamEvent{EventType: event.EventType}
	if event.ToolEvent == nil {
		held.Delta = event.Delta // a provider's proposal is read from its delta
		return held, nil
	}
	payload := *event.ToolEvent
	if len(payload.Arguments) > maxDetailBytes {
		// Over the limit the reader names them as omitted, by their length.
		payload.Arguments = append(json.RawMessage(nil), payload.Arguments[:maxDetailBytes+1]...)
	}
	var result *heldResult
	if whole := payload.Result; whole != nil {
		source := seam.Content{Blocks: append([]seam.ContentBlock(nil), whole.Content.Blocks...)}
		for i, block := range source.Blocks {
			if len(block.Text) > maxRedactedSource && !json.Valid([]byte(block.Text)) {
				source.Blocks[i].Text = safePrefix(block.Text, maxRedactedSource)
			}
		}
		result = &heldResult{isError: whole.IsError}
		result.content, result.truncated = redactedContent(source, maxDetailBytes)
		for i := range result.content {
			result.content[i].Text = strings.Clone(result.content[i].Text) // not a view of the whole output
		}
		payload.Result = nil
	}
	held.ToolEvent = &payload
	return held, result
}

func (r *heldResult) summary() string {
	if len(r.content) == 0 {
		return "empty retained result"
	}
	if r.content[0].Type == seam.ContentBlockImage {
		return "[image result]"
	}
	text := r.content[0].Text
	if len(text) > 160 {
		text = safePrefix(text, 159) + "…"
	}
	return summarize(text, 160)
}
