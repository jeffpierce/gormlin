package openai

import (
	"context"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// assistantImage replays one assistant-turn image: as an input_image the model
// can look at when this request may carry it, otherwise the shared text note
// in the visible assistant text so the model still knows what it made.
func (b *requestBuilder) assistantImage(block seam.ContentBlock, current *wireMessage) {
	if message, ok := b.generatedImageMessage(block); ok {
		b.pendingImages = append(b.pendingImages, message)
		return
	}
	b.replay.imageNotes++
	current.Content += provider.GeneratedMediaNote(block)
}

// logImageReplay records, once per dispatch on the wire, how earlier
// model-produced images were carried. Counts only.
func (a *Adapter) logImageReplay(ctx context.Context, req seam.DispatchRequest, r reasoningReplay) {
	if r.images == 0 && r.imageNotes == 0 {
		return
	}
	a.log.InfoContext(ctx, "openai history carried earlier generated images", "operation_id", req.Command.OperationID,
		"trace_id", req.Command.TraceID, "account_id", req.Binding.AccountID, "vendor_model_id", req.Binding.VendorModelID,
		"decision_point", "generated_image_replay", "replayed_as_input_image", r.images, "sent_as_text_note", r.imageNotes,
		"form", "user_input_image", "form_reason", "image_generation_call_ids_not_stored_with_store_false")
}

// replayableGeneratedImage is the one rule for which earlier generated image
// goes back to OpenAI as pixels: a stored image (never a named failure) from
// the hosted tool, made by this exact account, route type and chat model. The
// host hydrates exactly these blocks (image_delivery.go DeliversAssistantImage).
func replayableGeneratedImage(binding seam.BindingCoordinate, block seam.ContentBlock) bool {
	g := block.Generated
	return block.Type == seam.ContentBlockImage && g != nil && g.Failure == nil && block.URI != "" &&
		g.Tool == seam.GeneratedToolOpenAIImageGeneration && strings.HasPrefix(block.ProviderItemID, "ig_") &&
		g.AccountID != "" && g.AccountID == binding.AccountID && g.RouteTypeID == binding.RouteTypeID &&
		g.Model == binding.VendorModelID
}

// generatedImageMessage is the stateless replay of one generated image. With
// store=false OpenAI resolves an image_generation_call input item by its ig_
// id on the server and answers HTTP 404 "Item with id 'ig_…' not found. Items
// are not persisted when `store` is set to false." even when the item carries
// its base64 result (observed 2026-12-01, req_d8d12b39afc54001819b33a888540856);
// the image-generation guide's only multi-turn forms are previous_response_id
// and item_reference, both stored. Assistant content cannot hold an image, so
// the pixels go in a user-role message that says the model made them.
func (b *requestBuilder) generatedImageMessage(block seam.ContentBlock) (wireMessage, bool) {
	if !b.responses || !b.imageReplay || !replayableGeneratedImage(b.binding, block) {
		return wireMessage{}, false
	}
	url, err := imageDataURL(block)
	if err != nil {
		return wireMessage{}, false
	}
	note := generatedImageReplayNote(block)
	b.replay.images++
	return wireMessage{Role: "user", Content: note,
		Parts: []wirePart{{Type: "text", Text: note}, {Type: "image", ImageURL: url}}}, true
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

func generatedImageReplayNote(block seam.ContentBlock) string {
	g := block.Generated
	note := "[Gormlin: the image attached here is one you generated earlier in this conversation with your image generation tool"
	if g.Width > 0 && g.Height > 0 {
		note += fmt.Sprintf(" (%dx%d)", g.Width, g.Height)
	}
	note += ". It is re-attached so you can see it, because OpenAI does not keep it between requests. The user did not send it."
	if prompt := []rune(g.RevisedPrompt); len(prompt) > 0 {
		if len(prompt) > 600 {
			prompt = append(prompt[:600], '…')
		}
		note += fmt.Sprintf(" Prompt it was drawn from: %q", string(prompt))
	}
	return note + "]"
}
