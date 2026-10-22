package message

import "github.com/jeffpierce/gormlin/internal/seam"

// newestMessage locates the newest user message in a request's current turn.
// Its ordinary images are the only ones always sent. Earlier images in the
// turn, including sequence zero and earlier queued messages, join the replay
// order; subagent images can also join it so they never refuse the parent.
type newestMessage struct {
	turn   int // index into WorkingTurns.Turns; currentInput for Command.Input; noNewest when none
	images int // trailing top-level images of that content that belong to it; allImages for every one
	// admitted: the message passed send admission (admitImageInput), which
	// refuses by name an image the model cannot take. Command.Input and the
	// sequence-zero turn are admitted; an inbox item delivered into a tool
	// round (sequence > 0) never was, and is already part of a running turn.
	admitted bool
}

const (
	currentInput = -1
	noNewest     = -2
	allImages    = -1
)

// findNewestMessage reads the newest user message from host-owned structure:
// the last user working turn that is not a tool result, and within merged
// inbox content the last item. Projection may add text around inbox items but
// never adds, drops, or reorders images, so the newest item's images are the
// trailing images of its content.
func findNewestMessage(req seam.DispatchRequest) newestMessage {
	if req.WorkingTurns == nil {
		return newestMessage{turn: currentInput, images: lastBatchItemImages(req.Command.InboxBatch), admitted: true}
	}
	turns := req.WorkingTurns.Turns
	for i := len(turns) - 1; i >= 0; i-- {
		turn := turns[i]
		if turn.Role != seam.WorkingTurnUser || !userAuthoredTurn(turn.Content) {
			continue
		}
		if turn.Sequence == 0 {
			return newestMessage{turn: i, images: lastBatchItemImages(req.Command.InboxBatch), admitted: true}
		}
		return newestMessage{turn: i, images: lastLinkedItemImages(turn)}
	}
	return newestMessage{turn: noNewest}
}

// userAuthoredTurn excludes tool-result turns and host prompt metadata.
func userAuthoredTurn(content seam.Content) bool {
	authored := false
	for _, block := range content.Blocks {
		if block.ToolResult != nil || block.Type == seam.ContentBlockToolResult {
			return false
		}
		if !block.HostPromptMetadata {
			authored = true
		}
	}
	return authored
}

func lastBatchItemImages(batch []seam.InboxItem) int {
	if len(batch) == 0 {
		return allImages
	}
	return topLevelImages(batch[len(batch)-1].Content.Blocks)
}

// lastLinkedItemImages counts the images of the last inbox item delivered in
// a tool-round turn. That item's blocks end the turn, followed only by the
// closing marker when the item was projected as an untrusted source.
func lastLinkedItemImages(turn seam.WorkingTurn) int {
	var last *seam.WorkingTurnControlLink
	for i := range turn.ControlLinks {
		link := &turn.ControlLinks[i]
		if link.InboxItemID != "" && (last == nil || link.InboxBlockStart >= last.InboxBlockStart) {
			last = link
		}
	}
	if last == nil {
		return allImages
	}
	blocks := turn.Content.Blocks
	end := len(blocks)
	if end > 0 && blocks[end-1].HostInboxBoundary < 0 {
		end--
	}
	start := end - last.InboxBlockCount
	if last.InboxBlockCount < 0 || start < 0 {
		return allImages
	}
	return topLevelImages(blocks[start:end])
}

func topLevelImages(blocks []seam.ContentBlock) int {
	n := 0
	for _, block := range blocks {
		if block.Type == seam.ContentBlockImage {
			n++
		}
	}
	return n
}
