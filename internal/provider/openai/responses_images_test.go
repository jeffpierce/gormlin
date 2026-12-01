package openai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The Responses image_generation_call wire contract: usage facts for pricing,
// a named failure row for a failed call, and replay in the form OpenAI takes
// back with store=false (a user-side input_image), only for this account
// and only while the tool is offered; otherwise a text note.

type witnessMediaStore struct{ stored, failed int }

func (s *witnessMediaStore) StoreGeneratedImage(_ context.Context, img seam.GeneratedImage) (seam.ContentBlock, error) {
	s.stored++
	media := img.Media
	return seam.ContentBlock{Type: seam.ContentBlockImage, ProviderItemID: img.ProviderItemID, MediaType: "image/png",
		URI: "gormlin-objects://sha256/aa/bb/aabb" + strings.Repeat("0", 60), Size: int64(len(img.Data)), Generated: &media}, nil
}

func (s *witnessMediaStore) FailedGeneratedImage(_ context.Context, itemID string, media seam.GeneratedMedia, code, message string) seam.ContentBlock {
	s.failed++
	media.Failure = &seam.GeneratedMediaFailure{Code: code, Message: message}
	return seam.ContentBlock{Type: seam.ContentBlockImage, ProviderItemID: itemID, Generated: &media}
}

func imageBinding() seam.BindingCoordinate {
	return seam.BindingCoordinate{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route",
		RouteTypeID: RouteType, VendorModelID: "gpt-6-luna", ExecutionMode: seam.ExecutionModeOrdinary}
}

func TestResponsesImageCallFactsAndFailureRow(t *testing.T) {
	ok := `{"id":"ig_1","type":"image_generation_call","status":"completed","result":"` + base64.StdEncoding.EncodeToString([]byte("png")) + `","size":"1024x1536","quality":"high"}`
	failed := `{"id":"ig_2","type":"image_generation_call","status":"failed","error":{"code":"moderation_blocked","message":"Blocked by the safety system."}}`
	stream := "data: {\"type\":\"response.output_item.added\",\"item\":{\"id\":\"ig_2\",\"type\":\"image_generation_call\",\"status\":\"in_progress\"}}\n\n" +
		"data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"output\":[" + ok + "," + failed + "]," +
		"\"usage\":{\"input_tokens\":10,\"output_tokens\":5,\"total_tokens\":15,\"input_tokens_details\":{\"cached_tokens\":0},\"output_tokens_details\":{\"reasoning_tokens\":0}}}}\n\n"
	media := &witnessMediaStore{}
	req := seam.DispatchRequest{Binding: imageBinding(), ModelMedia: media, RequestSettings: &seam.ModelRequestSettings{ImageGeneration: true},
		Command: seam.SendCommand{Stream: true, MessageID: "message"}}
	sink := &recordingSink{}
	obs := &dispatchObs{log: slog.New(slog.NewTextHandler(io.Discard, nil)), events: map[string]int{}, handled: map[string]bool{}}
	out, err := (&Adapter{}).responses(withObs(context.Background(), obs), req, sink, strings.NewReader(stream), seam.DispatchOutcome{})
	if err != nil || out.AssistantContent == nil || len(out.AssistantContent.Blocks) != 2 || media.stored != 1 || media.failed != 1 {
		t.Fatalf("image calls not kept: out=%+v err=%v media=%+v", out.AssistantContent, err, media)
	}
	if f := out.AssistantContent.Blocks[1].Generated.Failure; f == nil || f.Code != "moderation_blocked" || f.Message != "Blocked by the safety system." {
		t.Fatalf("failure row: %+v", out.AssistantContent.Blocks[1])
	}
	var cardFailed bool
	for _, ev := range sink.events {
		cardFailed = cardFailed || (ev.EventType == seam.StreamToolCompleted && ev.UnderlyingCause != nil && ev.UnderlyingCause.Reason == "moderation_blocked")
	}
	if !cardFailed {
		t.Fatalf("failed call's card did not close as a named failure: %+v", sink.events)
	}
	usage := obs.imageUsage(out.Usage)
	var facts map[string]int64
	if err := json.Unmarshal(usage.Facts, &facts); err != nil || facts["image_generation_images:gpt-image-2.6-sunburst:high:1024x1536"] != 1 ||
		facts["image_generation_failed"] != 1 || facts["prompt_tokens"] != 10 {
		t.Fatalf("usage facts: %s err=%v", usage.Facts, err)
	}
}

func TestGeneratedImageReplayFollowsOfferAndAccount(t *testing.T) {
	hydrated, _ := json.Marshal(map[string]string{"encoding": "base64", "data": base64.StdEncoding.EncodeToString([]byte("png!"))})
	image := seam.ContentBlock{Type: seam.ContentBlockImage, ProviderItemID: "ig_1", MediaType: "image/png", Size: 4, Data: hydrated,
		URI: "gormlin-objects://sha256/aa/bb/aabb" + strings.Repeat("0", 60),
		Generated: &seam.GeneratedMedia{Tool: seam.GeneratedToolOpenAIImageGeneration, AccountID: "account", RouteTypeID: RouteType,
			Model: "gpt-6-luna", Generator: "gpt-image-2.6-sunburst", RevisedPrompt: "a cat"}}
	history := seam.Transcript{Entries: []seam.TranscriptEntry{{Input: seam.TextContent("draw a cat"),
		Response: &seam.Content{Blocks: []seam.ContentBlock{image, {Type: seam.ContentBlockText, Text: "Here."}}}}}}
	encode := func(optIn bool, account seam.OpaqueID, model ...string) string {
		binding := imageBinding()
		binding.AccountID = account
		if len(model) > 0 {
			binding.VendorModelID = model[0]
		}
		req := seam.DispatchRequest{Binding: binding, History: history, RequestSettings: &seam.ModelRequestSettings{ImageGeneration: optIn},
			Command: seam.SendCommand{Input: seam.TextContent("make it bluer"), Stream: true}}
		if (&Adapter{}).DeliversAssistantImage(req, image) != (optIn && account == "account" && binding.VendorModelID == "gpt-6-luna") {
			t.Fatalf("host hydration and encoder replay disagree for %s/%s opt-in %v", account, binding.VendorModelID, optIn)
		}
		chat, _, err := encodeRequest(req, nil)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := encodeResponsesRequestWith(chat, hostedImageTool(imageGenerationOffer(req)))
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	// With store=false OpenAI resolves an image_generation_call by its ig_ id
	// and answers 404 (req_d8d12b39afc54001819b33a888540856), so the image goes
	// back as a user-side input_image after the assistant's turn, never by id.
	on := encode(true, "account")
	if strings.Contains(on, "image_generation_call") || strings.Contains(on, `"ig_1"`) ||
		!strings.Contains(on, `{"content":"Here.","role":"assistant"},{"content":[{"text":"[Gormlin: the image attached here is one you generated`) ||
		!strings.Contains(on, `{"image_url":"data:image/png;base64,cG5nIQ==","type":"input_image"}],"role":"user"}`) ||
		!strings.Contains(on, `Prompt it was drawn from: \"a cat\"`) ||
		!strings.Contains(on, `{"model":"gpt-image-2.6-sunburst","type":"image_generation"}`) {
		t.Fatalf("opted-in replay is not the stateless input_image form: %s", on)
	}
	// Off for the account, another account, or another chat model on the same
	// account (its reasoning item is not replayed, so neither is the call).
	for _, off := range []string{encode(false, "account"), encode(true, "other-account"), encode(true, "account", "gpt-5.5")} {
		if strings.Contains(off, "input_image") || strings.Contains(off, "cG5nIQ==") || !strings.Contains(off, "[Gormlin: an image generated earlier") {
			t.Fatalf("image replayed where it must be a note: %s", off)
		}
	}
}

// A reply OpenAI stops (here, incomplete for content_filter) after an image
// call started: the image the terminal output carries is still stored and
// shown (it was billed), and the call that never finished closes its card as
// a named failure instead of being left running.
func TestStoppedResponseSettlesStartedImageCalls(t *testing.T) {
	done := `{"id":"ig_a","type":"image_generation_call","status":"completed","result":"` + base64.StdEncoding.EncodeToString([]byte("png")) + `","size":"1024x1024","quality":"low"}`
	stream := "data: {\"type\":\"response.output_item.added\",\"item\":{\"id\":\"ig_a\",\"type\":\"image_generation_call\",\"status\":\"in_progress\"}}\n\n" +
		"data: {\"type\":\"response.output_item.added\",\"item\":{\"id\":\"ig_b\",\"type\":\"image_generation_call\",\"status\":\"in_progress\"}}\n\n" +
		"data: {\"type\":\"response.incomplete\",\"response\":{\"status\":\"incomplete\",\"incomplete_details\":{\"reason\":\"content_filter\"},\"output\":[" + done + "]," +
		"\"usage\":{\"input_tokens\":10,\"output_tokens\":5,\"total_tokens\":15,\"input_tokens_details\":{\"cached_tokens\":0},\"output_tokens_details\":{\"reasoning_tokens\":0}}}}\n\n"
	media := &witnessMediaStore{}
	req := seam.DispatchRequest{Binding: imageBinding(), ModelMedia: media, RequestSettings: &seam.ModelRequestSettings{ImageGeneration: true},
		Command: seam.SendCommand{Stream: true, MessageID: "message"}}
	sink := &recordingSink{}
	obs := &dispatchObs{log: slog.New(slog.NewTextHandler(io.Discard, nil)), events: map[string]int{}, handled: map[string]bool{}}
	_, err := (&Adapter{}).responses(withObs(context.Background(), obs), req, sink, strings.NewReader(stream), seam.DispatchOutcome{})
	if err == nil || obs.providerStopped != "content_filter" || media.stored != 1 || media.failed != 1 {
		t.Fatalf("stopped reply: err=%v stop=%q media=%+v", err, obs.providerStopped, media)
	}
	var shown, named, closed int
	for _, ev := range sink.events {
		if ev.EventType == seam.StreamContentDelta && ev.Delta != nil && len(ev.Delta.Blocks) == 1 && ev.Delta.Blocks[0].Generated != nil {
			if f := ev.Delta.Blocks[0].Generated.Failure; f != nil && f.Code == "provider_stopped_content_filter" {
				named++
			} else if f == nil {
				shown++
			}
		}
		if ev.EventType == seam.StreamToolCompleted && ev.ToolEvent != nil && ev.ToolEvent.Status {
			closed++
		}
	}
	if shown != 1 || named != 1 || closed != 2 {
		t.Fatalf("shown=%d named=%d closed cards=%d events=%+v", shown, named, closed, sink.events)
	}
	if usage := obs.imageUsage(nil); usage == nil || !strings.Contains(string(usage.Facts), "image_generation_images:gpt-image-2.6-sunburst:low:1024x1024") {
		t.Fatalf("the billed image must reach the usage facts: %+v", usage)
	}
}

// The one rejection that makes the message authority send a request again
// with the note: HTTP 400 unsupported_parameter on input for a request that
// replayed a generated image (an organization with Zero Data Retention,
// 2026-11-11). The same answer for a request that replayed none is not it.
func TestGeneratedImageReplayRejectionIsNamedOnlyWhenAnImageWasReplayed(t *testing.T) {
	refused := &HTTPError{Code: 400, ProviderCode: "unsupported_parameter", Param: "input", ReplayedImages: 1}
	if !refused.GeneratedImageReplayRejected() {
		t.Fatal("the Zero Data Retention answer to a replayed image is not recognised")
	}
	for _, other := range []*HTTPError{
		{Code: 400, ProviderCode: "unsupported_parameter", Param: "input"},
		{Code: 400, ProviderCode: "unsupported_parameter", Param: "tools", ReplayedImages: 1},
		{Code: 400, ProviderCode: "invalid_request_error", Param: "input", ReplayedImages: 1},
		{Code: 429, ProviderCode: "unsupported_parameter", Param: "input", ReplayedImages: 1},
	} {
		if other.GeneratedImageReplayRejected() {
			t.Fatalf("%+v was taken for a replay rejection", *other)
		}
	}
}
