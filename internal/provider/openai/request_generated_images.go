package openai

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// assistantImage replays one assistant-turn image. Neither endpoint takes an
// image in assistant content, so an earlier generated image (whatever model,
// account or route made it) goes as a user-side input_image when the current
// model's recorded capabilities take images (provider.GeneratedImageGate);
// otherwise the shared text note goes in the visible assistant text.
func (b *requestBuilder) assistantImage(block seam.ContentBlock, current *wireMessage) {
	if message, ok := b.generatedImageMessage(block); ok {
		b.pendingImages = append(b.pendingImages, message)
		return
	}
	current.Content += provider.GeneratedMediaNote(block)
}

// logImageReplay records, once per dispatch on the wire, how earlier
// model-produced images were carried. Counts only.
func (a *Adapter) logImageReplay(ctx context.Context, req seam.DispatchRequest, r reasoningReplay) {
	r.generated.Log(ctx, a.log, "openai", req)
}

// generatedImageMessage is the stateless replay of one generated image. It is
// never an image_generation_call item: with store=false OpenAI resolves that
// item by its ig_ id on the server and answers HTTP 404 "Item with id 'ig_.'
// not found. Items are not persisted when `store` is set to false." even when
// the item carries its base64 result (observed 2026-12-01,
// req_d8d12b39afc54001819b33a888540856). The pixels go in a user-role message
// that says the assistant made them; flushGeneratedImages places it.
func (b *requestBuilder) generatedImageMessage(block seam.ContentBlock) (wireMessage, bool) {
	send, reason := provider.GeneratedImageGate(b.route, block)
	if !send {
		b.replay.generated.Noted(block, reason)
		return wireMessage{}, false
	}
	data, mediaType, reason, ok := provider.GeneratedImageBytes(block, maxOpenAIImageBytes)
	if !ok {
		b.replay.generated.Noted(block, reason)
		return wireMessage{}, false
	}
	note := provider.GeneratedImageAttachedNote(block, reason == provider.ReplayTooLargeDownscaled)
	b.replay.images++
	b.replay.generated.Sent(block, reason)
	return wireMessage{Role: "user", Content: note,
		Parts: []wirePart{{Type: "text", Text: note}, {Type: "image", ImageURL: "data:" + mediaType + ";base64," + data, generated: true}}}, true
}

// flushGeneratedImages places the held image messages once every function
// call so far has its output, so no user message splits a call from its result.
func (b *requestBuilder) flushGeneratedImages() error {
	if len(b.pendingImages) == 0 || len(b.answered) < len(b.calls) {
		return nil
	}
	b.messages = append(b.messages, b.pendingImages...)
	b.pendingImages = nil
	return nil
}
