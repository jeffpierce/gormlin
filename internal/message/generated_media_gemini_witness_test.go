package message

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/provider/gemini"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Two turns on a Gemini 3 image model through the host: "draw X", then "make
// it orange". Turn one's recorded stream carries thought text, an unsigned
// interim thought image and the signed final image; the host stores only the
// final image. Turn two's request carries that image back in the model turn
// as inlineData with its original thoughtSignature (Google: image parts are
// signed and must be passed back exactly as received; Gemini 3 image editing
// validates strictly), read from the object store, and no interim image.

const witnessGeminiBinding = seam.OpaqueID("mb-gemini-flash-image")

type sequenceTransport struct {
	mu      sync.Mutex
	bodies  [][]byte
	streams []string
}

func (t *sequenceTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	body, _ := io.ReadAll(req.Body)
	t.mu.Lock()
	defer t.mu.Unlock()
	t.bodies = append(t.bodies, body)
	stream := t.streams[0]
	if len(t.streams) > 1 {
		t.streams = t.streams[1:]
	}
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"text/event-stream"}},
		Body: io.NopCloser(strings.NewReader(stream))}, nil
}

// historyStore keeps committed pairs so the second turn replays the first,
// as the durable conversation journal does.
type historyStore struct {
	*fakeStore
	entries []seam.TranscriptEntry
}

func (s *historyStore) LoadTranscript(ctx context.Context, id seam.OpaqueID) (seam.Transcript, error) {
	transcript, err := s.fakeStore.LoadTranscript(ctx, id)
	s.fakeStore.mu.Lock()
	transcript.Entries = append([]seam.TranscriptEntry(nil), s.entries...)
	s.fakeStore.mu.Unlock()
	return transcript, err
}

func (s *historyStore) CommitCompleted(ctx context.Context, res seam.Result, rec seam.Receipt, input seam.Content) (seam.Commit, error) {
	commit, err := s.fakeStore.CommitCompleted(ctx, res, rec, input)
	if err == nil {
		s.fakeStore.mu.Lock()
		s.entries = append(s.entries, seam.TranscriptEntry{ConversationGeneration: res.ConversationGeneration, MessageID: res.MessageID,
			Input: input, Response: res.Response, Outcome: seam.OutcomeCompleted, ReceiptID: rec.ReceiptID})
		s.fakeStore.mu.Unlock()
	}
	return commit, err
}

func TestGeneratedImageWitnessGeminiTwoTurnEdit(t *testing.T) {
	pngBytes := witnessPNG(t)
	final := base64.StdEncoding.EncodeToString(pngBytes)
	interim := base64.StdEncoding.EncodeToString([]byte("interim-thought-image"))
	first := "data: {\"candidates\":[{\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\"Planning a kite\",\"thought\":true}]}}],\"responseId\":\"r1\"}\n\n" +
		"data: {\"candidates\":[{\"content\":{\"role\":\"model\",\"parts\":[{\"inlineData\":{\"mimeType\":\"image/png\",\"data\":\"" + interim + "\"},\"thought\":true}]}}],\"responseId\":\"r1\"}\n\n" +
		"data: {\"candidates\":[{\"content\":{\"role\":\"model\",\"parts\":[{\"inlineData\":{\"mimeType\":\"image/png\",\"data\":\"" + final + "\"},\"thoughtSignature\":\"sig-final-image\"}]}," +
		"\"finishReason\":\"STOP\"}],\"responseId\":\"r1\",\"usageMetadata\":{\"promptTokenCount\":20,\"candidatesTokenCount\":1120,\"thoughtsTokenCount\":60," +
		"\"totalTokenCount\":1200,\"candidatesTokensDetails\":[{\"modality\":\"IMAGE\",\"tokenCount\":1120}]}}\n\n"
	second := "data: {\"candidates\":[{\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\"Done.\",\"thoughtSignature\":\"sig-2\"}]},\"finishReason\":\"STOP\"}]," +
		"\"responseId\":\"r2\",\"usageMetadata\":{\"promptTokenCount\":1300,\"candidatesTokenCount\":3,\"thoughtsTokenCount\":0,\"totalTokenCount\":1303}}\n\n"
	transport := &sequenceTransport{streams: []string{first, second}}
	binding := seam.BindingCoordinate{ModelBindingID: witnessGeminiBinding, AccountID: "acct-gemini", RouteInstanceID: "route-gemini",
		RouteTypeID: gemini.RouteType, VendorModelID: "gemini-3.1-flash-image", ExecutionMode: seam.ExecutionModeOrdinary}
	var logs syncBuffer // the turn event lands after commit, from the dispatch goroutine
	logger := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelInfo}))
	adapter, err := gemini.NewAdapter(binding, "https://generativelanguage.googleapis.com", &http.Client{Transport: transport}, nil, logger)
	if err != nil {
		t.Fatal(err)
	}
	store := objects.Store{Root: t.TempDir()}
	conversationID, headID := seam.NewOpaqueID(), seam.NewOpaqueID()
	messages := &historyStore{fakeStore: newFakeStore()}
	messages.seed(seam.Conversation{ConversationID: conversationID, HeadID: headID, Generation: 1, StandingAgentID: seam.StandingAgentID})
	done := make(chan seam.OpaqueID, 1)
	authority := New(Config{
		Adapters:  map[seam.OpaqueID]seam.ProviderAdapter{witnessGeminiBinding: adapter},
		Resolvers: map[seam.OpaqueID]seam.CredentialResolver{witnessGeminiBinding: witnessResolver{}},
		Catalog:   Catalog{witnessGeminiBinding: binding}, Store: messages, Classifier: fakeClassifier{},
		ConfigRevision: seam.ConfigRevisionString("witness-gemini"), ImageObjects: store, MediaObjects: store, Logger: logger,
		OnTerminal: func(id seam.OpaqueID) { done <- id },
	})
	t.Cleanup(authority.Close)
	send := func(text string) []seam.Result {
		messages.mu.Lock()
		current := messages.conversations[conversationID]
		messages.mu.Unlock()
		cmd := newTestCommand(conversationID, current.HeadID, current.Generation)
		cmd.ModelBindingID, cmd.Input = witnessGeminiBinding, seam.TextContent(text)
		sink := &fakeSink{}
		if _, err := authority.Send(context.Background(), cmd, sink); err != nil {
			t.Fatalf("Send %q: %v", text, err)
		}
		waitTerminal(t, done)
		_, _, results, _ := sink.snapshot()
		return results
	}

	results := send("Draw a kite on a beach.")
	if len(results) != 1 || results[0].Response == nil {
		t.Fatalf("turn one: %+v", results)
	}
	var image seam.ContentBlock
	for _, block := range results[0].Response.Blocks {
		if block.Type == seam.ContentBlockImage {
			if image.URI != "" {
				t.Fatalf("the interim thought image must not be kept: %+v", results[0].Response.Blocks)
			}
			image = block
		}
	}
	if image.URI == "" || image.ProviderPart == nil || image.ProviderPart.Signature != "sig-final-image" || image.Size != int64(len(pngBytes)) {
		t.Fatalf("final signed image not kept: %+v", image)
	}

	send("Make it orange.")
	var wire struct {
		Contents []struct {
			Role  string            `json:"role"`
			Parts []json.RawMessage `json:"parts"`
		} `json:"contents"`
	}
	if err := json.Unmarshal(transport.bodies[1], &wire); err != nil {
		t.Fatal(err)
	}
	signedImage := false
	for _, content := range wire.Contents {
		for _, raw := range content.Parts {
			var part struct {
				InlineData *struct {
					MimeType string `json:"mimeType"`
					Data     string `json:"data"`
				} `json:"inlineData"`
				ThoughtSignature string `json:"thoughtSignature"`
			}
			_ = json.Unmarshal(raw, &part)
			if part.InlineData != nil && part.InlineData.Data == interim {
				t.Fatalf("the interim thought image was sent back: %s", raw)
			}
			if content.Role == "model" && part.InlineData != nil {
				// Exactly the part Gemini sent: signature and inlineData, no
				// second union member such as an empty text.
				signedImage = part.ThoughtSignature == "sig-final-image" && part.InlineData.Data == final &&
					part.InlineData.MimeType == "image/png" && !strings.Contains(string(raw), `"text"`)
				t.Logf("turn two model part: inlineData %s %d base64 bytes, thoughtSignature %q", part.InlineData.MimeType, len(part.InlineData.Data), part.ThoughtSignature)
			}
		}
	}
	if !signedImage {
		t.Fatalf("turn two must replay the model's own image as signed inlineData: %s", transport.bodies[1])
	}
	t.Logf("turn two request: %s", strings.ReplaceAll(string(transport.bodies[1]), final, "<final image base64>"))
	text := logs.String()
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, "gemini history projection") || strings.Contains(line, "gemini dispatch ended") || strings.Contains(line, "generated image stored") {
			t.Log(line)
		}
	}
	for _, receipt := range []string{"\"thought_image_parts\":1", "\"own_signed_images_replayed\":1", "message: generated image stored"} {
		if !strings.Contains(text, receipt) {
			t.Fatalf("receipt %s missing:\n%s", receipt, text)
		}
	}
	if strings.Contains(text, final[:40]) || strings.Contains(text, "kite") {
		t.Fatalf("logs leaked image bytes or prompt text:\n%s", text)
	}
}
