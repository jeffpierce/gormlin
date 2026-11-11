package openai

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// assistantImage replays one assistant-turn image: the hosted-tool item when
// OpenAI can take it back, otherwise the shared text note in the visible
// assistant text so the model still knows what it made.
func (b *requestBuilder) assistantImage(role string, block seam.ContentBlock, current *wireMessage, flush func()) {
	if item, ok := b.imageGenerationItem(block); ok {
		flush()
		b.messages = append(b.messages, wireMessage{Role: role, ResponsesItems: []json.RawMessage{item}})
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
		"decision_point", "generated_image_replay", "replayed_as_image_generation_call", r.images, "sent_as_text_note", r.imageNotes)
}

// replayableGeneratedImage is the one rule for which earlier generated image
// goes back to OpenAI as an image_generation_call item: a stored image (never
// a named failure) from the hosted tool, with OpenAI's ig_ item id, made by
// this exact account, route type and chat model. The model gate matches
// reasoning replay (reasoning_replay.go admit): the call's id is replayed
// beside the reasoning item that produced it, and after a model switch that
// reasoning is dropped, so the image goes as the text note rather than as an
// item OpenAI may refuse for its missing reasoning item.
func replayableGeneratedImage(binding seam.BindingCoordinate, block seam.ContentBlock) bool {
	g := block.Generated
	return block.Type == seam.ContentBlockImage && g != nil && g.Failure == nil && block.URI != "" &&
		g.Tool == seam.GeneratedToolOpenAIImageGeneration && strings.HasPrefix(block.ProviderItemID, "ig_") &&
		g.AccountID != "" && g.AccountID == binding.AccountID && g.RouteTypeID == binding.RouteTypeID &&
		g.Model == binding.VendorModelID
}

// imageGenerationItem replays one image in the form the Responses API takes
// back without server-side storage (store=false): an image_generation_call
// input item whose id, status and base64 result are required. It applies only
// while the tool is offered on this request (so the host hydrated the bytes)
// and only to a replayableGeneratedImage. Anything else is the text note.
func (b *requestBuilder) imageGenerationItem(block seam.ContentBlock) (json.RawMessage, bool) {
	g := block.Generated
	if !b.responses || !b.imageReplay || !replayableGeneratedImage(b.binding, block) {
		return nil, false
	}
	url, err := imageDataURL(block)
	if err != nil {
		return nil, false
	}
	_, payload, ok := strings.Cut(url, ";base64,")
	if !ok || payload == "" {
		return nil, false
	}
	item := map[string]any{"type": "image_generation_call", "id": block.ProviderItemID, "status": "completed", "result": payload}
	if g.RevisedPrompt != "" {
		item["revised_prompt"] = g.RevisedPrompt
	}
	raw, err := json.Marshal(item)
	if err != nil {
		return nil, false
	}
	b.replay.images++
	return raw, true
}
