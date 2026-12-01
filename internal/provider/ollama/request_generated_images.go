package ollama

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// maxReplayImageBytes is Gormlin's own bound for one earlier generated image
// sent back to Ollama, which documents no per-image limit: it keeps the
// base64 image under this adapter's 32 MiB request bound (http.go).
const maxReplayImageBytes = 20 << 20

// generatedImages holds earlier generated images bound for a user message.
// Ollama's chat templates give images to user messages, so each one goes in
// a user message after its assistant turn, once every tool call so far has
// its result, so nothing lands between a call and its result.
type generatedImages struct {
	route   *seam.RouteModelCoordinate
	tally   provider.GeneratedImageReplay
	notes   []string
	images  []json.RawMessage
	results int // tool results seen, against len(requestBuilder.calls)
}

// DeliversAssistantImage: an earlier generated image, whatever model, account
// or route made it, goes back as a user image when this model's recorded
// capabilities take images (provider.GeneratedImageGate). Unknown support is
// the note here, unlike a user's own attachment. The host reads exactly those.
func (*Adapter) DeliversAssistantImage(req seam.DispatchRequest, block seam.ContentBlock) bool {
	send, _ := provider.GeneratedImageGate(req.RouteModel, block)
	return send
}

// assistantImage holds one earlier generated image for a user message, or
// writes the shared note into the assistant text and records why.
func (b *requestBuilder) assistantImage(block seam.ContentBlock, current *wireMessage) {
	g := &b.generated
	send, reason := provider.GeneratedImageGate(g.route, block)
	if send {
		data, _, sizeReason, ok := provider.GeneratedImageBytes(block, maxReplayImageBytes)
		reason = sizeReason
		if ok {
			value, _ := json.Marshal(data)
			g.notes = append(g.notes, provider.GeneratedImageAttachedNote(block, sizeReason == provider.ReplayTooLargeDownscaled))
			g.images = append(g.images, value)
			g.tally.Sent(block, sizeReason)
			return
		}
	}
	g.tally.Noted(block, reason)
	current.Content += provider.GeneratedMediaNote(block)
}

// flushGeneratedImages places the held images in one user message.
func (b *requestBuilder) flushGeneratedImages() {
	g := &b.generated
	if len(g.images) == 0 || g.results < len(b.calls) {
		return
	}
	b.messages = append(b.messages, wireMessage{Role: "user", Content: strings.Join(g.notes, "\n"), Images: g.images})
	g.notes, g.images = nil, nil
}

// logGeneratedImages writes the per-dispatch replay line for the request
// actually sent (not the pre-flight encode).
func (a *Adapter) logGeneratedImages(req seam.DispatchRequest, g generatedImages) {
	g.tally.Log(context.Background(), a.log, "ollama", req)
}
