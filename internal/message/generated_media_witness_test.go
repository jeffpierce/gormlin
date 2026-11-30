package message

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/provider/openai"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The model-output media contract end to end through the host: a real
// OpenAI adapter decodes a real-shaped Responses stream carrying a hosted
// image_generation_call; the host stores the image in a real object store;
// the stream shows a live card and the image; the committed transcript keeps
// the image block with provenance; the usage facts carry the image for
// pricing. No network: the transport replays the recorded stream.

const witnessOpenAIBinding = seam.OpaqueID("mb-openai-luna")

type witnessHTTPHandle struct{}

func (witnessHTTPHandle) ReferenceID() seam.CredentialReferenceID { return "credref-openai-witness" }
func (witnessHTTPHandle) Generation() int64                       { return 1 }
func (witnessHTTPHandle) AuthClass() seam.AuthClass               { return seam.AuthClassAPIKey }
func (witnessHTTPHandle) Apply(req *http.Request) error {
	req.Header.Set("Authorization", "Bearer witness")
	return nil
}

type witnessResolver struct{}

func (witnessResolver) Reference() seam.CredentialReferenceID { return "credref-openai-witness" }
func (witnessResolver) Resolve(context.Context) (seam.CredentialHandle, error) {
	return witnessHTTPHandle{}, nil
}

type witnessTransport struct {
	mu     sync.Mutex
	bodies [][]byte
	stream string
}

func (t *witnessTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	body, _ := io.ReadAll(req.Body)
	t.mu.Lock()
	t.bodies = append(t.bodies, body)
	t.mu.Unlock()
	return &http.Response{StatusCode: 200, Header: http.Header{"X-Request-Id": []string{"req_witness"}},
		Body: io.NopCloser(strings.NewReader(t.stream))}, nil
}

func witnessPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 64, 48))
	for y := 0; y < 48; y++ {
		for x := 0; x < 64; x++ {
			img.Set(x, y, color.RGBA{uint8(x * 4), uint8(y * 5), 160, 255})
		}
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// witnessStream is the event order OpenAI documents for a hosted image call:
// output_item.added, the image call's progress events, output_item.done with
// the base64 result, the assistant's text, then response.completed repeating
// the full output with usage.
func witnessStream(result string) string {
	item := fmt.Sprintf(`{"id":"ig_witness1","type":"image_generation_call","status":"completed","result":%q,`+
		`"revised_prompt":"A small gradient tile in teal and violet","size":"1024x1024","quality":"medium","background":"opaque","output_format":"png"}`, result)
	events := []string{
		`{"type":"response.created","response":{"status":"in_progress"}}`,
		`{"type":"response.output_item.added","output_index":0,"item":{"id":"ig_witness1","type":"image_generation_call","status":"in_progress"}}`,
		`{"type":"response.image_generation_call.in_progress","output_index":0,"item_id":"ig_witness1"}`,
		`{"type":"response.image_generation_call.generating","output_index":0,"item_id":"ig_witness1"}`,
		`{"type":"response.output_item.done","output_index":0,"item":` + item + `}`,
		`{"type":"response.output_text.delta","item_id":"msg_witness","delta":"Here is your tile."}`,
		`{"type":"response.completed","response":{"status":"completed","service_tier":"default","output":[` + item +
			`,{"id":"msg_witness","type":"message","content":[{"type":"output_text","text":"Here is your tile."}]}],` +
			`"usage":{"input_tokens":1200,"output_tokens":90,"total_tokens":1290,"input_tokens_details":{"cached_tokens":0,"cache_write_tokens":0},"output_tokens_details":{"reasoning_tokens":40}}}}`,
	}
	var out strings.Builder
	for _, event := range events {
		out.WriteString("data: " + event + "\n\n")
	}
	return out.String()
}

func TestGeneratedImageWitnessOpenAIHostedToolThroughHost(t *testing.T) {
	pngBytes := witnessPNG(t)
	transport := &witnessTransport{stream: witnessStream(base64.StdEncoding.EncodeToString(pngBytes))}
	binding := seam.BindingCoordinate{ModelBindingID: witnessOpenAIBinding, AccountID: "acct-openai-work", RouteInstanceID: "route-openai-work",
		RouteTypeID: openai.RouteType, VendorModelID: "gpt-6-luna", ExecutionMode: seam.ExecutionModeOrdinary}
	var logs syncBuffer // the turn event lands after commit, from the dispatch goroutine
	logger := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelInfo}))
	adapter, err := openai.NewAdapter(binding, "https://api.openai.com", &http.Client{Transport: transport}, nil, logger)
	if err != nil {
		t.Fatal(err)
	}
	store := objects.Store{Root: t.TempDir()}
	conversationID, headID := seam.NewOpaqueID(), seam.NewOpaqueID()
	messages := newFakeStore()
	messages.seed(seam.Conversation{ConversationID: conversationID, HeadID: headID, Generation: 1, StandingAgentID: seam.StandingAgentID})
	general := seam.GeneralSettings{DefaultPermissionTier: seam.PermissionTierFull, ImageGenerationAccounts: []seam.OpaqueID{binding.AccountID}}
	done := make(chan seam.OpaqueID, 1)
	authority := New(Config{
		Adapters:  map[seam.OpaqueID]seam.ProviderAdapter{witnessOpenAIBinding: adapter},
		Resolvers: map[seam.OpaqueID]seam.CredentialResolver{witnessOpenAIBinding: witnessResolver{}},
		Catalog:   Catalog{witnessOpenAIBinding: binding}, Store: messages, Classifier: fakeClassifier{},
		ConfigRevision: seam.ConfigRevisionString("witness-1"), ImageObjects: store, MediaObjects: store, Logger: logger,
		ReadAdmissionConfig: func(context.Context) (seam.ConfigRevision, seam.GeneralSettings, error) {
			return seam.ConfigRevisionString("witness-1"), general, nil
		},
		OnTerminal: func(id seam.OpaqueID) { done <- id },
	})
	t.Cleanup(authority.Close)
	cmd := newTestCommand(conversationID, headID, 1)
	cmd.ModelBindingID, cmd.Input = witnessOpenAIBinding, seam.TextContent("Draw me a small gradient tile.")
	sink := &fakeSink{}
	if _, err := authority.Send(context.Background(), cmd, sink); err != nil {
		t.Fatalf("Send: %v", err)
	}
	waitTerminal(t, done)
	_, stream, results, _ := sink.snapshot()

	// 1. The request offered the hosted tool pinned to gpt-image-2.6-sunburst, and the
	// host told the model images are available.
	var sent struct {
		Tools []map[string]any `json:"tools"`
		Input []map[string]any `json:"input"`
	}
	if err := json.Unmarshal(transport.bodies[0], &sent); err != nil {
		t.Fatal(err)
	}
	offered := false
	for _, tool := range sent.Tools {
		offered = offered || (tool["type"] == "image_generation" && tool["model"] == "gpt-image-2.6-sunburst")
	}
	if !offered || !strings.Contains(string(transport.bodies[0]), "Gormlin image output: images you generate are saved") {
		t.Fatalf("hosted tool or host truth missing from request: %s", transport.bodies[0])
	}

	// 2. The stream showed a live card, then the stored image, then the card closed.
	var card, closed, image bool
	var shown seam.ContentBlock
	for _, ev := range stream {
		if ev.ToolEvent != nil && ev.ToolEvent.Status && ev.ToolEvent.Name == "Generating image" {
			card = true
		}
		if ev.EventType == seam.StreamToolCompleted && ev.ToolEvent != nil && ev.ToolEvent.Status {
			closed = true
		}
		if ev.EventType == seam.StreamContentDelta && ev.Delta != nil && len(ev.Delta.Blocks) == 1 && ev.Delta.Blocks[0].Generated != nil {
			image, shown = true, ev.Delta.Blocks[0]
		}
	}
	if !card || !closed || !image || len(shown.Data) != 0 {
		t.Fatalf("live card/image not observed: card=%v closed=%v image=%v data=%d", card, closed, image, len(shown.Data))
	}

	// 3. The object store holds exactly the provider's bytes at the URI.
	ref := objects.Ref{Digest: shown.URI[strings.LastIndex(shown.URI, "/")+1:], MediaType: "image/png", Size: int64(len(pngBytes))}
	kept, err := store.Read(context.Background(), ref)
	if err != nil || !bytes.Equal(kept, pngBytes) || shown.MediaType != "image/png" || shown.Size != int64(len(pngBytes)) {
		t.Fatalf("stored object mismatch: err=%v block=%+v", err, shown)
	}

	// 4. The committed transcript keeps image then text, with provenance.
	if len(results) != 1 || results[0].Response == nil || len(results[0].Response.Blocks) != 2 {
		t.Fatalf("committed response: %+v", results)
	}
	committed := results[0].Response.Blocks
	g := committed[0].Generated
	if committed[0].Type != seam.ContentBlockImage || committed[0].URI != shown.URI || g == nil || g.Generator != "gpt-image-2.6-sunburst" ||
		g.Tool != seam.GeneratedToolOpenAIImageGeneration || g.AccountID != binding.AccountID || g.Width != 64 || g.Height != 48 ||
		g.RevisedPrompt != "A small gradient tile in teal and violet" || committed[0].ProviderItemID != "ig_witness1" ||
		committed[1].Text != "Here is your tile." {
		t.Fatalf("committed blocks: %+v / %+v", committed, g)
	}
	durable, _ := json.Marshal(results[0].Response)
	t.Logf("committed response JSON: %s", durable)

	// 5. Logs carry the receipts and never the bytes or the prompt.
	text := logs.String()
	for _, receipt := range []string{"openai hosted image_generation tool offered", "openai image generation started",
		"message: generated image stored", "openai image generation call finished", "message: image output capability"} {
		if !strings.Contains(text, receipt) {
			t.Fatalf("log receipt %q missing:\n%s", receipt, text)
		}
	}
	if strings.Contains(text, "gradient tile") || strings.Contains(text, base64.StdEncoding.EncodeToString(pngBytes)[:40]) {
		t.Fatalf("logs leaked the prompt or image bytes:\n%s", text)
	}
	for _, line := range strings.Split(strings.TrimSpace(text), "\n") {
		if strings.Contains(line, "image") {
			t.Log(line)
		}
	}

	// 6. The operator turns the account's opt-in off: the next turn offers no
	// tool and the model is told the exact Admin path to give the user.
	general.ImageGenerationAccounts = nil
	transport.stream = "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"output\":[{\"id\":\"msg_2\",\"type\":\"message\"," +
		"\"content\":[{\"type\":\"output_text\",\"text\":\"Image generation is off for this account.\"}]}],\"usage\":{\"input_tokens\":9,\"output_tokens\":7,\"total_tokens\":16}}}\n\n"
	messages.mu.Lock()
	current := messages.conversations[conversationID]
	messages.mu.Unlock()
	next := newTestCommand(conversationID, current.HeadID, current.Generation)
	next.ModelBindingID, next.Input = witnessOpenAIBinding, seam.TextContent("Draw another one.")
	if _, err := authority.Send(context.Background(), next, &fakeSink{}); err != nil {
		t.Fatalf("second Send: %v", err)
	}
	waitTerminal(t, done)
	second := string(transport.bodies[1])
	if strings.Contains(second, `"image_generation"`) ||
		!strings.Contains(second, "Image generation is off for this account — enable it in Admin → Providers.") ||
		!strings.Contains(second, "OpenAI's built-in image generation is turned off for the account") ||
		!strings.Contains(second, "a tool offered in this request can make it, use that tool") {
		t.Fatalf("opted-out request offered the tool or hid the Admin path: %s", second)
	}
	if !strings.Contains(logs.String(), "message: image output off for this account; the model is told the Admin path") {
		t.Fatalf("opt-out decision not logged:\n%s", logs.String())
	}
}
