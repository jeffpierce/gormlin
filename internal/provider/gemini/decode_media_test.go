package gemini

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type mediaStoreSpy struct{ images []seam.GeneratedImage }

func (s *mediaStoreSpy) StoreGeneratedImage(_ context.Context, img seam.GeneratedImage) (seam.ContentBlock, error) {
	s.images = append(s.images, img)
	media := img.Media
	return seam.ContentBlock{Type: seam.ContentBlockImage, MediaType: img.MediaType, URI: "gormlin-objects://sha256/aa/bb/aabb" + strings.Repeat("0", 60),
		Size: int64(len(img.Data)), Generated: &media}, nil
}

func (s *mediaStoreSpy) FailedGeneratedImage(_ context.Context, id string, media seam.GeneratedMedia, code, message string) seam.ContentBlock {
	media.Failure = &seam.GeneratedMediaFailure{Code: code, Message: message}
	return seam.ContentBlock{Type: seam.ContentBlockImage, ProviderItemID: id, Generated: &media}
}

// An image-output model's inlineData image is kept and shown instead of
// failing the turn; its image tokens are a named usage fact for pricing.
func TestImageOutputModelReplyKeepsTheImage(t *testing.T) {
	binding := testBinding()
	binding.VendorModelID = "gemini-2.5-flash-image"
	media := &mediaStoreSpy{}
	req := seam.DispatchRequest{Binding: binding, ModelMedia: media, Command: seam.SendCommand{MessageID: "message", Stream: true}, StreamID: "stream"}
	data := base64.StdEncoding.EncodeToString([]byte("png-bytes"))
	raw := "data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"Here you go.\"},{\"inlineData\":{\"mimeType\":\"image/png\",\"data\":\"" + data +
		"\"},\"thoughtSignature\":\"sig\"}]},\"finishReason\":\"STOP\"}],\"usageMetadata\":{\"promptTokenCount\":10,\"candidatesTokenCount\":1300," +
		"\"candidatesTokensDetails\":[{\"modality\":\"IMAGE\",\"tokenCount\":1290},{\"modality\":\"TEXT\",\"tokenCount\":10}]}}\n\n"
	sink := &testSink{}
	out, facts, _, err := decode(context.Background(), strings.NewReader(raw), req, sink, binding)
	if err != nil || out.AssistantContent == nil || len(out.AssistantContent.Blocks) != 2 || len(media.images) != 1 {
		t.Fatalf("image reply not kept: out=%+v err=%v", out.AssistantContent, err)
	}
	image := out.AssistantContent.Blocks[1]
	if image.Type != seam.ContentBlockImage || image.Generated == nil || image.Generated.Tool != seam.GeneratedToolGeminiInlineData ||
		image.Generated.Model != "gemini-2.5-flash-image" || image.ProviderPart == nil || string(media.images[0].Data) != "png-bytes" {
		t.Fatalf("image block: %+v", image)
	}
	shown := false
	for _, ev := range sink.events {
		shown = shown || (ev.EventType == seam.StreamContentDelta && ev.Delta != nil && ev.Delta.Blocks[0].Generated != nil)
	}
	if !shown || facts["candidates_image_token_count"] != 1290 {
		t.Fatalf("image not streamed (%v) or image tokens not a fact: %v", shown, facts)
	}
	if profile := chatProfileFor("models/gemini-2.5-flash-image"); profile.unavailable != "" || profile.functionCalling {
		t.Fatalf("image-output Gemini model must be a limited chat choice: %+v", profile)
	}
	// A model family name is advice, never an exclusion: Imagen stays out of
	// pickers because Google lists it for predict, not generateContent.
	if profile := chatProfileFor("models/imagen-4.0-generate-001"); profile.unavailable != "" || profile.note == "" {
		t.Fatalf("Imagen's family name must give an advisory note, not an exclusion code: %+v", profile)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"models":[{"name":"models/imagen-4.0-generate-001","supportedGenerationMethods":["predict"]},`+
			`{"name":"models/gemini-2.5-flash-image","supportedGenerationMethods":["generateContent"]}]}`)
	}))
	defer server.Close()
	list, err := DiscoverModelsWithHTTP(context.Background(), server.Client(), server.URL, func(*http.Request) error { return nil })
	if err != nil || len(list.Models) != 1 || list.Models[0].ID != "models/gemini-2.5-flash-image" {
		t.Fatalf("Imagen (predict only) must stay out of the chat inventory: %+v err=%v", list.Models, err)
	}
}

// A Gemini 3 image model always thinks and may draw interim "thought images"
// first (Google: thinking "cannot be disabled", "up to two interim images",
// thought image parts carry no signature). The recorded shape: thought text,
// an unsigned thought image, then the signed final image. The thought image
// is counted, never stored or shown, and the turn ends with the final image.
func TestGemini3ThoughtImageIsSkippedAndFinalImageKept(t *testing.T) {
	binding := testBinding()
	binding.VendorModelID = "gemini-3.1-flash-image"
	media := &mediaStoreSpy{}
	req := seam.DispatchRequest{Binding: binding, ModelMedia: media, Command: seam.SendCommand{MessageID: "message", Stream: true}, StreamID: "stream"}
	interim := base64.StdEncoding.EncodeToString([]byte("interim-png"))
	final := base64.StdEncoding.EncodeToString([]byte("final-png"))
	raw := "data: {\"candidates\":[{\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\"Composing a kite on a beach\",\"thought\":true}]}}]}\n\n" +
		"data: {\"candidates\":[{\"content\":{\"role\":\"model\",\"parts\":[{\"inlineData\":{\"mimeType\":\"image/png\",\"data\":\"" + interim + "\"},\"thought\":true}]}}]}\n\n" +
		"data: {\"candidates\":[{\"content\":{\"role\":\"model\",\"parts\":[{\"inlineData\":{\"mimeType\":\"image/png\",\"data\":\"" + final + "\"},\"thoughtSignature\":\"sig-final\"}]}," +
		"\"finishReason\":\"STOP\"}],\"usageMetadata\":{\"promptTokenCount\":12,\"candidatesTokenCount\":1120,\"thoughtsTokenCount\":80,\"totalTokenCount\":1212," +
		"\"candidatesTokensDetails\":[{\"modality\":\"IMAGE\",\"tokenCount\":1120}]}}\n\n"
	sink := &testSink{}
	d := newDecoder(req, sink, binding, "")
	if err := d.run(context.Background(), strings.NewReader(raw)); err != nil {
		t.Fatalf("a thought image must not fail the turn: %v", err)
	}
	if len(media.images) != 1 || string(media.images[0].Data) != "final-png" {
		t.Fatalf("only the final image is stored: %+v", media.images)
	}
	if d.tally.thoughtImages != 1 || d.tally.signedThoughtImages != 0 || d.tally.images != 1 {
		t.Fatalf("tally: %+v", d.tally)
	}
	blocks := d.out.AssistantContent.Blocks
	if len(blocks) != 2 || blocks[0].Type != seam.ContentBlockReasoning || blocks[1].Type != seam.ContentBlockImage ||
		blocks[1].ProviderPart == nil || blocks[1].ProviderPart.Signature != "sig-final" {
		t.Fatalf("assistant content: %+v", blocks)
	}
	images := 0
	for _, ev := range sink.events {
		if ev.EventType == seam.StreamContentDelta && ev.Delta != nil && ev.Delta.Blocks[0].Generated != nil {
			images++
		}
	}
	if images != 1 || d.out.TerminalEventType != seam.StreamMessageCompleted {
		t.Fatalf("shown images=%d terminal=%s", images, d.out.TerminalEventType)
	}
}
