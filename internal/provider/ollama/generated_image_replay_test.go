package ollama

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Jeff, 2026-12-01 13:44 ("Go with A"): an image gpt-6.2-sol generated earlier
// reaches an Ollama model whose recorded capabilities take images in a user
// message's images, after the tool result, and is the note when the model
// takes no images or its support is unknown (never guessed from the name).
func encodeWithForeignImage(t *testing.T, modalities []string) (wireRequest, string) {
	return encodeForeignImage(t, modalities, true)
}

func encodeForeignImage(t *testing.T, modalities []string, answered bool) (wireRequest, string) {
	t.Helper()
	hydrated, _ := json.Marshal(map[string]string{"encoding": "base64", "data": base64.StdEncoding.EncodeToString([]byte("png!"))})
	image := seam.ContentBlock{Type: seam.ContentBlockImage, MediaType: "image/png", Size: 4, Data: hydrated,
		URI: "gormlin-objects://sha256/aa/bb/aabb" + strings.Repeat("0", 60), ProviderItemID: "ig_1",
		Generated: &seam.GeneratedMedia{Tool: seam.GeneratedToolOpenAIImageGeneration, AccountID: "acct-openai", Model: "gpt-6.2-sol"}}
	call := seam.ToolCall{ID: "call-1", IDSource: seam.ToolCallIDProvider, Name: "look", Arguments: json.RawMessage(`{}`)}
	binding := seam.BindingCoordinate{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route",
		RouteTypeID: relayRoute, RouteGeneration: 1, VendorModelID: "gemma4:27b", ExecutionMode: seam.ExecutionModeOrdinary}
	req := seam.DispatchRequest{Binding: binding,
		Command: seam.SendCommand{ModelBindingID: binding.ModelBindingID, ExecutionMode: seam.ExecutionModeOrdinary},
		WorkingTurns: &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{
			{Role: seam.WorkingTurnUser, Content: seam.TextContent("draw a cat")},
			{Role: seam.WorkingTurnAssistant, Content: seam.Content{Blocks: []seam.ContentBlock{image, {Type: seam.ContentBlockToolUse, ToolCall: &call}}}},
			{Role: seam.WorkingTurnUser, Content: seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolResult,
				ToolResult: &seam.ToolResult{ToolCallID: "call-1", Content: seam.TextContent("seen")}}}}},
			{Role: seam.WorkingTurnUser, Content: seam.TextContent("what is in it?")}}}}
	if !answered {
		req.WorkingTurns.Turns = append(req.WorkingTurns.Turns[:2], req.WorkingTurns.Turns[3])
	}
	if modalities != nil {
		req.RouteModel = &seam.RouteModelCoordinate{Capabilities: &seam.ModelCapabilities{InputModalities: modalities}}
	}
	var log bytes.Buffer
	a := &Adapter{binding: binding, log: slog.New(slog.NewTextHandler(&log, nil))}
	var reasoning foreignReasoning
	raw, _, err := a.encodeWithPlan(req, false, &requestPlan{temperature: decideTemperature(req, dispatchFacts{})}, &reasoning)
	if err != nil {
		t.Fatal(err)
	}
	var wire wireRequest
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	return wire, log.String()
}

func TestEarlierOpenAIImageReachesOllamaVisionModel(t *testing.T) {
	wire, log := encodeWithForeignImage(t, []string{"text", "image"})
	raw, _ := json.Marshal(wire.Messages)
	imageAt, toolAt := -1, -1
	for i, m := range wire.Messages {
		if len(m.Images) > 0 {
			imageAt = i
			if m.Role != "user" || string(m.Images[0]) != `"`+base64.StdEncoding.EncodeToString([]byte("png!"))+`"` || !strings.Contains(m.Content, "by gpt-6.2-sol") {
				t.Fatalf("image not in a user message with its note: %s", raw)
			}
		}
		if m.Role == "tool" {
			toolAt = i
		}
	}
	if imageAt < 0 || toolAt < 0 || imageAt <= toolAt || strings.Contains(string(raw), "It is not re-sent") {
		t.Fatalf("image at %d, tool result at %d: %s", imageAt, toolAt, raw)
	}
	for _, want := range []string{"history carried earlier generated images", "adapter=ollama", "receiving_model=gemma4:27b",
		`made_by_models="gpt-6.2-sol=1"`, "replayed_as_input_image=1"} {
		if !strings.Contains(log, want) {
			t.Fatalf("log missing %q: %s", want, log)
		}
	}
}

// imggate review 3: an image held behind a tool call that never got its
// result is the note (call_without_result), never dropped and counted sent.
func TestOllamaHeldImageBehindUnansweredCallIsTheNote(t *testing.T) {
	wire, log := encodeForeignImage(t, []string{"text", "image"}, false)
	raw, _ := json.Marshal(wire.Messages)
	if strings.Contains(string(raw), `"images"`) || !strings.Contains(string(raw), "It is not re-sent") {
		t.Fatalf("want the note: %s", raw)
	}
	for _, want := range []string{"replayed_as_input_image=0", "sent_as_text_note=1", `reasons="call_without_result=1"`} {
		if !strings.Contains(log, want) {
			t.Fatalf("log missing %q: %s", want, log)
		}
	}
}

func TestEarlierOpenAIImageIsOllamaNoteWithoutRecordedImageInput(t *testing.T) {
	for reason, modalities := range map[string][]string{"model_no_image_input": {"text"}, "capability_unknown": nil} {
		wire, log := encodeWithForeignImage(t, modalities)
		raw, _ := json.Marshal(wire.Messages)
		if strings.Contains(string(raw), `"images"`) || !strings.Contains(string(raw), "[Gormlin: an image generated earlier") ||
			!strings.Contains(log, `reasons="`+reason+`=1"`) {
			t.Fatalf("%s: want the note: %s\n%s", reason, raw, log)
		}
	}
}
