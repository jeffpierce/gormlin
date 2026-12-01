package anthropic

import (
	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// DeliversAssistantImage: an earlier generated image, whatever model, account
// or route made it, goes back as a user-side image block when this model's
// recorded capabilities take images (provider.GeneratedImageGate). The host
// reads exactly those blocks; every other one stays a reference for the note.
func (*Adapter) DeliversAssistantImage(req seam.DispatchRequest, block seam.ContentBlock) bool {
	send, _ := provider.GeneratedImageGate(req.RouteModel, block)
	return send
}

// generatedImages carries earlier generated images out of assistant turns.
// The Messages API takes images from the user only, so each one goes in a
// user message after its assistant turn, held until every tool_use so far has
// its tool_result so nothing lands between a call and its result.
type generatedImages struct {
	route   *seam.RouteModelCoordinate
	tally   provider.GeneratedImageReplay
	pending []apiContentBlock
	held    []provider.HeldGeneratedImage // the images in pending, counted once placed
	open    map[seam.OpaqueID]bool
}

func newGeneratedImages(capabilities *seam.ModelCapabilities) *generatedImages {
	return &generatedImages{route: &seam.RouteModelCoordinate{Capabilities: capabilities}, open: map[seam.OpaqueID]bool{}}
}

// track follows tool_use / tool_result pairing across turns.
func (g *generatedImages) track(block seam.ContentBlock) {
	if block.Type == seam.ContentBlockToolUse && block.ToolCall != nil {
		g.open[block.ToolCall.ID] = true
	}
	if block.Type == seam.ContentBlockToolResult && block.ToolResult != nil {
		delete(g.open, block.ToolResult.ToolCallID)
	}
}

// assistantImage decides one assistant-turn image. keep=false means it moved
// to the pending user-side images; otherwise the returned note replaces it.
func (g *generatedImages) assistantImage(block seam.ContentBlock) (seam.ContentBlock, bool) {
	send, reason := provider.GeneratedImageGate(g.route, block)
	if send {
		data, mediaType, sizeReason, ok := provider.GeneratedImageBytes(block, maxAnthropicImageBytes)
		if ok {
			note := provider.GeneratedImageAttachedNote(block, sizeReason == provider.ReplayTooLargeDownscaled)
			g.pending = append(g.pending, apiContentBlock{Type: "text", Text: &note},
				apiContentBlock{Type: "image", Source: &apiImageSource{Type: "base64", MediaType: mediaType, Data: data}})
			g.held = append(g.held, provider.HeldGeneratedImage{Block: block, SizeReason: sizeReason})
			return block, false
		}
		reason = sizeReason
	}
	g.tally.Noted(block, reason)
	return seam.ContentBlock{Type: seam.ContentBlockText, Text: provider.GeneratedMediaNote(block)}, true
}

// flush places the held images once no tool call is waiting for its result:
// at the end of the last user message, or in a new user message.
func (g *generatedImages) flush(messages *[]apiMessage) {
	if len(g.pending) == 0 || len(g.open) > 0 {
		return
	}
	if n := len(*messages); n > 0 && (*messages)[n-1].Role == "user" {
		(*messages)[n-1].Content = append((*messages)[n-1].Content, g.pending...)
	} else {
		appendMessage(messages, "user", g.pending)
	}
	g.tally.Placed(g.held)
	g.pending, g.held = nil, nil
}

// finish runs after the last turn. Images still held wait on a tool call that
// never got its result: placing them would split that call from its result,
// so each goes as the note (reason call_without_result) at the end of the
// request instead of being dropped.
func (g *generatedImages) finish(messages *[]apiMessage) {
	if len(g.held) == 0 {
		return
	}
	notes := make([]apiContentBlock, 0, len(g.held))
	for _, note := range g.tally.Unplaced(g.held) {
		notes = append(notes, apiContentBlock{Type: "text", Text: &note})
	}
	if n := len(*messages); n > 0 && (*messages)[n-1].Role == "user" {
		(*messages)[n-1].Content = append((*messages)[n-1].Content, notes...)
	} else {
		appendMessage(messages, "user", notes)
	}
	g.pending, g.held = nil, nil
}
