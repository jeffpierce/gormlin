package openai

import (
	"context"
	"encoding/json"
	"sort"
	"strings"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// imageCallFields are the image_generation_call output item fields, embedded
// in responsesOutputItem so the same decode serves stream and terminal items.
type imageCallFields struct {
	Status        string `json:"status"`
	Result        string `json:"result"`
	RevisedPrompt string `json:"revised_prompt"`
	Size          string `json:"size"`
	Quality       string `json:"quality"`
	Background    string `json:"background"`
	OutputFormat  string `json:"output_format"`
	Error         *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// responsesImages follows the hosted image_generation calls of one dispatch.
// A live status card opens when a call starts; the final image is stored the
// moment its output item is done (seam/generated_media.go) and emitted, and
// finishResponses keeps that same block in AssistantContent. Image bytes and
// prompts never reach a log.
type responsesImages struct {
	req      seam.DispatchRequest
	blocks   map[string]seam.ContentBlock
	cards    map[string]bool
	facts    map[string]int64
	partials int
}

func newResponsesImages(req seam.DispatchRequest) *responsesImages {
	return &responsesImages{req: req, blocks: map[string]seam.ContentBlock{}, cards: map[string]bool{}, facts: map[string]int64{}}
}

// imageEventType names the SSE events this tracker reads.
func imageEventType(kind string) bool {
	return strings.HasPrefix(kind, "response.image_generation_call.") ||
		kind == "response.output_item.added" || kind == "response.output_item.done"
}

// event handles one SSE event. Items that are not image calls are ignored.
func (r *responsesImages) event(ctx context.Context, sink seam.StreamSink, seq *int64, kind string, raw []byte) error {
	var chunk struct {
		ItemID string              `json:"item_id"`
		Item   responsesOutputItem `json:"item"`
	}
	if json.Unmarshal(raw, &chunk) != nil {
		obsFrom(ctx).warn(rejectResponse("image_event_unreadable", "openai: image generation event unreadable: "+kind))
		return nil
	}
	switch kind {
	case "response.output_item.added":
		if chunk.Item.Type == "image_generation_call" {
			return r.open(ctx, sink, seq, chunk.Item.ID)
		}
	case "response.output_item.done":
		// Kept now when the item carries its image or its failure; an item
		// without either is kept from the terminal response instead.
		item := chunk.Item
		if item.Type == "image_generation_call" && (item.Result != "" || item.Status == "failed" || item.Error != nil) {
			_, err := r.record(ctx, sink, seq, item)
			return err
		}
	case "response.image_generation_call.in_progress", "response.image_generation_call.generating":
		return r.open(ctx, sink, seq, chunk.ItemID)
	case "response.image_generation_call.partial_image":
		r.partials++
	}
	return nil
}

func (r *responsesImages) open(ctx context.Context, sink seam.StreamSink, seq *int64, itemID string) error {
	if itemID == "" || r.cards[itemID] {
		return nil
	}
	if _, done := r.blocks[itemID]; done {
		return nil
	}
	r.cards[itemID] = true
	obsFrom(ctx).imageCall(ctx, "openai image generation started", itemID, nil)
	delta, payload := provider.ImageCardStart(imageCardID(itemID), ImageGenerationModel)
	return r.emit(sink, seq, seam.StreamToolStarted, delta, imageCardID(itemID), payload, nil)
}

// record stores (or fails) one image call once and emits it; a later sighting
// of the same item returns the kept block without emitting again.
func (r *responsesImages) record(ctx context.Context, sink seam.StreamSink, seq *int64, item responsesOutputItem) (seam.ContentBlock, error) {
	if block, ok := r.blocks[item.ID]; ok {
		return block, nil
	}
	media := seam.GeneratedMedia{Tool: seam.GeneratedToolOpenAIImageGeneration, RouteTypeID: r.req.Binding.RouteTypeID,
		AccountID: r.req.Binding.AccountID, Model: r.req.Binding.VendorModelID, Generator: ImageGenerationModel,
		RevisedPrompt: item.RevisedPrompt, Size: item.Size, Quality: item.Quality, Background: item.Background}
	var block seam.ContentBlock
	switch {
	case item.Status == "failed" || item.Error != nil:
		code, message := "provider_failed", "OpenAI reported the image generation failed."
		if item.Error != nil {
			code = boundedCode(item.Error.Code)
			if item.Error.Message != "" {
				message = item.Error.Message // shown in the transcript only, never logged
			}
		}
		block = provider.FailedGeneratedImage(ctx, r.req.ModelMedia, item.ID, media, code, message)
	case item.Result == "":
		block = provider.FailedGeneratedImage(ctx, r.req.ModelMedia, item.ID, media, "no_image_returned",
			"OpenAI finished the image call without an image (status "+boundedCode(item.Status)+").")
	default:
		r.facts["image_generation_images:"+ImageGenerationModel+":"+factToken(item.Quality)+":"+factToken(item.Size)]++
		data, declared, err := provider.DecodeGeneratedBase64(item.Result)
		if err != nil {
			block = provider.FailedGeneratedImage(ctx, r.req.ModelMedia, item.ID, media, "invalid_image_payload",
				"OpenAI's image payload could not be decoded.")
			break
		}
		if declared == "" && item.OutputFormat != "" {
			declared = "image/" + strings.ToLower(item.OutputFormat)
		}
		block, _ = provider.RecordGeneratedImage(ctx, r.req.ModelMedia, seam.GeneratedImage{Data: data, MediaType: declared,
			ProviderItemID: item.ID, Media: media})
	}
	if block.Generated != nil && block.Generated.Failure != nil {
		r.facts["image_generation_failed"]++
	}
	r.blocks[item.ID] = block
	obsFrom(ctx).imageCall(ctx, "openai image generation call finished", item.ID, &block)
	id := item.ID
	if err := r.emitDelta(sink, seq, provider.GeneratedImageDelta(block), &id); err != nil {
		return block, err
	}
	if !r.cards[item.ID] {
		return block, nil
	}
	delta, payload, cause := provider.ImageCardDone(imageCardID(item.ID), block)
	return block, r.emit(sink, seq, seam.StreamToolCompleted, delta, imageCardID(item.ID), payload, cause)
}

// abandon names every image call that started but never produced a kept
// result before the response ended (failed, or missing from the terminal
// output), so its card closes as a failure and the transcript says why.
func (r *responsesImages) abandon(ctx context.Context, sink seam.StreamSink, seq *int64, code, message string) ([]seam.ContentBlock, error) {
	var named []seam.ContentBlock
	ids := make([]string, 0, len(r.cards))
	for itemID := range r.cards {
		ids = append(ids, itemID)
	}
	sort.Strings(ids)
	for _, itemID := range ids {
		if _, done := r.blocks[itemID]; done {
			continue
		}
		item := responsesOutputItem{ID: itemID, Type: "image_generation_call"}
		item.Status, item.Error = "failed", &struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		}{Code: code, Message: message}
		block, err := r.record(ctx, sink, seq, item)
		if err != nil {
			return named, err
		}
		named = append(named, block)
	}
	return named, nil
}

func (r *responsesImages) emitDelta(sink seam.StreamSink, seq *int64, delta *seam.Content, itemID *string) error {
	ev := event(r.req, *seq, seam.StreamContentDelta, delta, false)
	ev.ProviderItemID = itemID
	if err := sink.Emit(ev); err != nil {
		return err
	}
	*seq++
	return nil
}

func (r *responsesImages) emit(sink seam.StreamSink, seq *int64, kind seam.StreamEventType, delta *seam.Content, cardID string,
	payload *seam.ToolStreamPayload, cause *seam.UnderlyingCause) error {
	ev := event(r.req, *seq, kind, delta, false)
	ev.ProviderItemID, ev.ToolEvent, ev.UnderlyingCause = &cardID, payload, cause
	if err := sink.Emit(ev); err != nil {
		return err
	}
	*seq++
	return nil
}

func imageCardID(itemID string) string { return "openai-image-" + itemID }

// factToken keeps a usage fact key bounded and free of separators.
func factToken(value string) string {
	value = boundedCode(value)
	if value == "" {
		return "unreported"
	}
	return strings.ReplaceAll(value, ":", "_")
}

// toolUsage records the image tool's token counts as OpenAI reported them
// (tool_usage.image_gen), under image_generation_tool_tokens:<generator>:<kind>.
// OpenAI bills the 2.6 image models by these tokens and publishes no
// per-image price, so without them every such image was named unpriced.
// A count OpenAI left out is not recorded; nothing is estimated.
func (r *responsesImages) toolUsage(usage *responsesImageGenUsage) {
	if r == nil || usage == nil {
		return
	}
	record := func(kind string, tokens *int64) {
		if tokens != nil && *tokens > 0 {
			r.facts["image_generation_tool_tokens:"+ImageGenerationModel+":"+kind] += *tokens
		}
	}
	if d := usage.InputDetails; d != nil {
		record("text_input", d.TextTokens)
		record("image_input", d.ImageTokens)
	}
	if d := usage.CachedDetails; d != nil {
		record("cached_text_input", d.CachedTextTokens)
		record("cached_image_input", d.CachedImageTokens)
	}
	if d := usage.OutputDetails; d != nil && d.ImageTokens != nil {
		record("image_output", d.ImageTokens)
	} else {
		// An image model's output is image tokens; the detail can be omitted.
		record("image_output", usage.OutputTokens)
	}
}

// usageFacts merges this dispatch's image counts into the provider usage, so
// the attempt's estimate prices them (internal/pricing/openai_images.go).
func (r *responsesImages) usageFacts(usage *seam.Usage) *seam.Usage {
	if r == nil || (len(r.facts) == 0 && r.partials == 0) {
		return usage
	}
	if usage == nil {
		usage = &seam.Usage{Source: responsesSource, Confidence: "provider_reported"}
	}
	facts := map[string]int64{}
	if len(usage.Facts) > 0 {
		_ = json.Unmarshal(usage.Facts, &facts)
	}
	for key, value := range r.facts {
		facts[key] += value
	}
	if r.partials > 0 {
		facts["image_generation_partial_images:"+ImageGenerationModel] += int64(r.partials)
	}
	raw, err := json.Marshal(facts)
	if err == nil {
		usage.Facts = raw
	}
	return usage
}
