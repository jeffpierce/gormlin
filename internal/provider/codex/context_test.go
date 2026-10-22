package codex

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func testImageBlock(data []byte) seam.ContentBlock {
	digest := sha256.Sum256(data)
	encoded := base64.StdEncoding.EncodeToString(data)
	payload, _ := json.Marshal(hydratedImage{Encoding: "base64", Data: encoded})
	hash := hex.EncodeToString(digest[:])
	return seam.ContentBlock{Type: seam.ContentBlockImage, URI: "gormlin-objects://sha256/" + hash[:2] + "/" + hash[2:4] + "/" + hash, MediaType: "image/png", Size: int64(len(data)), Data: payload}
}

func TestBuildContextInputPlainTextWithoutHistory(t *testing.T) {
	got, err := buildContextInput(seam.Transcript{}, seam.Content{Blocks: []seam.ContentBlock{
		{Type: seam.ContentBlockText, Text: "one"}, {Type: seam.ContentBlockText, Text: "two"},
	}}, false)
	if err != nil || got != "one\n\ntwo" {
		t.Fatalf("plain projection = %q, %v", got, err)
	}
}

func TestBuildContextInputPreservesOrderedHistoryAndNestedToolData(t *testing.T) {
	history := seam.Transcript{Entries: []seam.TranscriptEntry{{
		MessageID: "m1", MessageGeneration: 3, Outcome: seam.OutcomeCompleted,
		Input: seam.TextContent("old question"), Response: &seam.Content{Blocks: []seam.ContentBlock{{
			Type:       seam.ContentBlockToolResult,
			ToolResult: &seam.ToolResult{ToolCallID: "call-1", Content: seam.TextContent("tool answer")},
		}}},
	}}}
	got, err := buildContextInput(history, seam.TextContent("new question"), true)
	if err != nil {
		t.Fatal(err)
	}
	var packet struct {
		HistoricalMessages []contextMessage `json:"historical_messages"`
		CurrentUserInput   contextMessage   `json:"current_user_input"`
	}
	if err := json.Unmarshal([]byte(got), &packet); err != nil {
		t.Fatal(err)
	}
	if len(packet.HistoricalMessages) != 2 || packet.HistoricalMessages[0].Role != "user" || packet.HistoricalMessages[1].Role != "assistant" {
		t.Fatalf("history roles/order = %#v", packet.HistoricalMessages)
	}
	if packet.CurrentUserInput.Role != "user" || !strings.Contains(got, "tool answer") || !strings.Contains(got, "call-1") {
		t.Fatalf("packet lost current or tool provenance: %s", got)
	}
}

func TestBuildContextInputsPreservesNestedImagesAsTypedInputs(t *testing.T) {
	image := testImageBlock([]byte("verified screenshot bytes"))
	history := seam.Transcript{Entries: []seam.TranscriptEntry{{
		Input: seam.TextContent("old"), Response: &seam.Content{Blocks: []seam.ContentBlock{{
			Type:       seam.ContentBlockToolResult,
			ToolResult: &seam.ToolResult{Content: seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: "captured"}, image}}},
		}}},
	}}}
	inputs, err := buildContextInputs(history, seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: "look"}, image}}, true)
	if err != nil || len(inputs) != 3 || inputs[0].Type != "text" || inputs[1].Type != "image" || inputs[2].Type != "image" {
		t.Fatalf("typed inputs = %#v, %v", inputs, err)
	}
	if !strings.Contains(inputs[0].Text, "image_input_slot") || strings.Contains(inputs[0].Text, image.URI) || strings.Contains(inputs[0].Text, base64.StdEncoding.EncodeToString([]byte("verified screenshot bytes"))) {
		t.Fatalf("context packet leaked reference or bytes: %s", inputs[0].Text)
	}
	if inputs[1].URL != inputs[2].URL || !strings.HasPrefix(inputs[1].URL, "data:image/png;base64,") {
		t.Fatalf("native image payloads = %#v", inputs[1:])
	}
}

func TestBuildContextInputImportsUnsupportedMediaByAttachmentReference(t *testing.T) {
	audio := seam.ContentBlock{Type: seam.ContentBlockAudio, URI: "gormlin-objects://sha256/ab/cd/abcd", MediaType: "audio/wav", Size: 44}
	history := seam.Transcript{Entries: []seam.TranscriptEntry{{
		MessageID: "prior", Input: seam.TextContent("question"),
		Response: &seam.Content{Blocks: []seam.ContentBlock{{
			Type:       seam.ContentBlockToolResult,
			ToolResult: &seam.ToolResult{ToolCallID: "call-audio", Content: seam.Content{Blocks: []seam.ContentBlock{audio}}},
		}}},
	}}}
	got, err := buildContextInput(history, seam.TextContent("follow up"), true)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"audio attachment was not attached as media", "audio/wav", "44 bytes", audio.URI, "call-audio", "follow up"} {
		if !strings.Contains(got, want) {
			t.Fatalf("native import fallback omitted %q: %s", want, got)
		}
	}
	if strings.Contains(got, "base64,") {
		t.Fatalf("unsupported audio was represented as media bytes: %s", got)
	}
}

func TestNormalizeTurnStartPreservesNativeImageUnion(t *testing.T) {
	params := turnStartParams{ThreadID: "thread", Input: []appserver.UserInput{
		{Type: "text", Text: "look"}, appserver.ImageInputURL("data:image/png;base64,YQ=="),
	}}
	wire, err := NormalizeTurnStartParams(params)
	if err != nil || len(wire.Input) != 2 || wire.Input[1].Type != "image" || wire.Input[1].URL != "data:image/png;base64,YQ==" {
		t.Fatalf("normalized turn/start = %#v, %v", wire, err)
	}
}

func TestCodexImageCapabilitySurvivesProductionWrappers(t *testing.T) {
	for _, adapter := range []interface{ SupportsImageInput() bool }{
		(*Adapter)(nil), (*FactoryAdapter)(nil), (*ManagedAdapter)(nil),
	} {
		if !adapter.SupportsImageInput() {
			t.Fatalf("%T did not advertise its implemented image input path", adapter)
		}
	}
}

func TestNativeToolReplyUsesOnlyHydratedCanonicalImageBytes(t *testing.T) {
	block := testImageBlock([]byte("image bytes"))
	reply := hostToolResponse(seam.ToolResult{Content: seam.Content{Blocks: []seam.ContentBlock{block}}})
	if !reply.Success || len(reply.ContentItems) != 1 || reply.ContentItems[0].Type != "inputImage" || !strings.HasPrefix(reply.ContentItems[0].ImageURL, "data:image/png;base64,") {
		t.Fatalf("hydrated image reply = %#v", reply)
	}
	block.Data = nil
	reply = hostToolResponse(seam.ToolResult{Content: seam.Content{Blocks: []seam.ContentBlock{block}}})
	if reply.Success || len(reply.ContentItems) != 1 || reply.ContentItems[0].Type != "inputText" || strings.Contains(*reply.ContentItems[0].Text, block.URI) {
		t.Fatalf("unhydrated image reply exposed a reference: %#v", reply)
	}
}
