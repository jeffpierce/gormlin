package codex

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type codexMediaSpy struct{ stored [][]byte }

func (s *codexMediaSpy) StoreGeneratedImage(_ context.Context, img seam.GeneratedImage) (seam.ContentBlock, error) {
	s.stored = append(s.stored, img.Data)
	media := img.Media
	return seam.ContentBlock{Type: seam.ContentBlockImage, ProviderItemID: img.ProviderItemID, MediaType: "image/png",
		URI: "gormlin-objects://sha256/aa/bb/aabb" + strings.Repeat("0", 60), Size: int64(len(img.Data)), Generated: &media}, nil
}

func (s *codexMediaSpy) FailedGeneratedImage(_ context.Context, id string, media seam.GeneratedMedia, code, message string) seam.ContentBlock {
	media.Failure = &seam.GeneratedMediaFailure{Code: code, Message: message}
	return seam.ContentBlock{Type: seam.ContentBlockImage, ProviderItemID: id, Generated: &media}
}

type codexEventSpy struct{ events []seam.StreamEvent }

func (s *codexEventSpy) Emit(ev seam.StreamEvent) error {
	s.events = append(s.events, ev)
	return nil
}

// A completed Codex imageGeneration item (app-server protocol v2: result is
// the base64 image) is kept as model-output media and shown after its row; a
// usage-limit failure is a named failure row, not a missing image.
func TestCodexImageGenerationItemBecomesTranscriptImage(t *testing.T) {
	media, sink := &codexMediaSpy{}, &codexEventSpy{}
	var seq int64
	var evidence []seam.Evidence
	turn := turnEmitter{a: &Adapter{}, log: slog.New(slog.NewTextHandler(io.Discard, nil)), session: &seam.ProviderSession{},
		sink: sink, seq: &seq, messageID: "message", evidence: &evidence, signals: newTurnSignals(), ctx: context.Background(),
		media: media, binding: seam.BindingCoordinate{AccountID: "chatgpt", RouteTypeID: "RT-OPENAI-SUBSCRIPTION-APPSERVER", VendorModelID: "gpt-6-luna"}}
	item, _ := json.Marshal(map[string]any{"id": "ig_c1", "type": "imageGeneration", "status": "completed",
		"result": base64.StdEncoding.EncodeToString([]byte("codex-png")), "revisedPrompt": "a lighthouse", "savedPath": "C:/x.png"})
	if err := turn.recordImageGeneration(item, "ig_c1"); err != nil {
		t.Fatal(err)
	}
	failed, _ := json.Marshal(map[string]any{"id": "ig_c2", "type": "imageGeneration", "status": "failed", "result": "",
		"failure": map[string]any{"type": "usageLimitExceeded", "limitId": "images", "resetsAt": 1792000000}})
	if err := turn.recordImageGeneration(failed, "ig_c2"); err != nil {
		t.Fatal(err)
	}
	if len(media.stored) != 1 || string(media.stored[0]) != "codex-png" || len(sink.events) != 2 {
		t.Fatalf("stored=%q events=%d", media.stored, len(sink.events))
	}
	image, failure := sink.events[0].Delta.Blocks[0], sink.events[1].Delta.Blocks[0]
	if sink.events[0].EventType != seam.StreamContentDelta || image.Generated.Tool != seam.GeneratedToolCodexImageGeneration ||
		image.Generated.RevisedPrompt != "a lighthouse" || image.URI == "" {
		t.Fatalf("image event: %+v", sink.events[0])
	}
	if failure.Generated.Failure == nil || failure.Generated.Failure.Code != "usage_limit_exceeded" ||
		!strings.Contains(failure.Generated.Failure.Message, "resets at") {
		t.Fatalf("failure event: %+v", failure.Generated)
	}
}

type userAgentTransport struct{ Transport }

func (userAgentTransport) ServerUserAgent() string {
	return "gormlin-managed/0.164.0-alpha.2 (Windows 10.0.26200; x86_64) unknown"
}

// Codex since aabf13307a sends the image as an attachment reference
// ({fileId}) with savedPath, and no inline result. The image on disk is
// stored like any other; an image Gormlin cannot read is named with its path
// and attachment id, never reported as "no image".
func TestCodexImageGenerationFileReferenceVariants(t *testing.T) {
	media, sink := &codexMediaSpy{}, &codexEventSpy{}
	var seq int64
	var evidence []seam.Evidence
	turn := turnEmitter{a: &Adapter{}, log: slog.New(slog.NewTextHandler(io.Discard, nil)), session: &seam.ProviderSession{},
		sink: sink, seq: &seq, messageID: "message", evidence: &evidence, signals: newTurnSignals(), ctx: context.Background(),
		media: media, binding: seam.BindingCoordinate{AccountID: "chatgpt", RouteTypeID: "RT-OPENAI-SUBSCRIPTION-APPSERVER", VendorModelID: "gpt-6-luna"},
		codexVersion: codexVersionOf(userAgentTransport{})}
	if turn.codexVersion != "0.164.0-alpha.2" {
		t.Fatalf("codex version token: %q", turn.codexVersion)
	}
	saved := filepath.Join(t.TempDir(), "ig_f1.png")
	if err := os.WriteFile(saved, []byte("png-on-disk"), 0o600); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(t.TempDir(), "gone.png")
	items := []map[string]any{
		{"id": "ig_f1", "type": "imageGeneration", "status": "completed", "fileId": "file_abc123", "revisedPrompt": "a kite", "savedPath": saved, "failure": nil},
		{"id": "ig_f2", "type": "imageGeneration", "status": "completed", "fileId": "file_def456", "revisedPrompt": nil, "failure": nil},
		{"id": "ig_f3", "type": "imageGeneration", "status": "completed", "result": "", "savedPath": missing, "revisedPrompt": nil, "failure": nil},
	}
	for _, item := range items {
		raw, _ := json.Marshal(item)
		if err := turn.recordImageGeneration(raw, item["id"].(string)); err != nil {
			t.Fatal(err)
		}
	}
	if len(media.stored) != 1 || string(media.stored[0]) != "png-on-disk" || len(sink.events) != 3 {
		t.Fatalf("stored=%q events=%d", media.stored, len(sink.events))
	}
	if image := sink.events[0].Delta.Blocks[0]; image.URI == "" || image.Generated.RevisedPrompt != "a kite" {
		t.Fatalf("saved-path image not kept: %+v", image)
	}
	fileOnly, gone := sink.events[1].Delta.Blocks[0].Generated.Failure, sink.events[2].Delta.Blocks[0].Generated.Failure
	if fileOnly == nil || fileOnly.Code != "codex_image_file_reference_unreadable" || !strings.Contains(fileOnly.Message, "file_def456") {
		t.Fatalf("file-id-only image must be named, not 'no image': %+v", fileOnly)
	}
	if gone == nil || gone.Code != "codex_image_file_reference_unreadable" || !strings.Contains(gone.Message, missing) ||
		!strings.Contains(gone.Message, "saved_path_unreadable") {
		t.Fatalf("unreadable saved path must be named with its path: %+v", gone)
	}
}
