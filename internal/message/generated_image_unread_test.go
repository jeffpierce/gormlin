package message

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/provider/openai"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func unreadTestSetup(t *testing.T) (*Authority, seam.ProviderAdapter, *bytes.Buffer, func(op seam.OpaqueID, uri string, size int64) seam.DispatchRequest) {
	t.Helper()
	store := objects.Store{Root: t.TempDir()}
	binding := seam.BindingCoordinate{ModelBindingID: "mb-openai", AccountID: "acct-openai", RouteInstanceID: "route-openai",
		RouteTypeID: openai.RouteType, VendorModelID: "gpt-6-luna", ExecutionMode: seam.ExecutionModeOrdinary}
	adapter, err := openai.NewAdapter(binding, "https://api.openai.com", &http.Client{}, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	authority := New(Config{Store: newFakeStore(), Classifier: fakeClassifier{}, ImageObjects: store, MediaObjects: store,
		Logger: slog.New(slog.NewTextHandler(&log, nil))})
	t.Cleanup(authority.Close)
	request := func(op seam.OpaqueID, uri string, size int64) seam.DispatchRequest {
		image := seam.ContentBlock{Type: seam.ContentBlockImage, URI: uri, Size: size, MediaType: "image/png",
			Generated: &seam.GeneratedMedia{Tool: seam.GeneratedToolOpenAIImageGeneration, AccountID: "acct-openai", Model: "gpt-6.2-sol"}}
		req := seam.DispatchRequest{Binding: binding,
			RouteModel: &seam.RouteModelCoordinate{Capabilities: &seam.ModelCapabilities{InputModalities: []string{"text", "image"}}},
			History:    seam.Transcript{Entries: []seam.TranscriptEntry{{Input: seam.TextContent("draw"), Response: &seam.Content{Blocks: []seam.ContentBlock{image}}}}},
			Command:    seam.SendCommand{Input: seam.TextContent("again")}}
		req.Command.OperationID, req.Command.ConversationID = op, "conv-unread"
		return req
	}
	return authority, adapter, &log, request
}

// imggate review 4 (gormlin:284): a stored image that stays unreadable sends
// the note on every turn of that chat; on the third operation that finds it
// unreadable the host says so once as a WARN. Redispatches of one operation
// count once, and the WARN is not repeated.
func TestUnreadGeneratedImageWarnsOnceWhenSustained(t *testing.T) {
	authority, adapter, log, request := unreadTestSetup(t)
	missing := "gormlin-objects://sha256/ab/cd/abcd" + strings.Repeat("0", 60)
	warnings := func() int { return strings.Count(log.String(), "earlier generated image stays unreadable") }
	for i, op := range []seam.OpaqueID{"op-1", "op-1", "op-2", "op-3", "op-4", "op-5"} {
		if _, _, err := authority.hydrateImages(context.Background(), adapter, request(op, missing, 4096), false); err != nil {
			t.Fatalf("op %s: a history image must never refuse the turn: %v", op, err)
		}
		want := 0
		if i >= 3 { // op-3 is the third distinct operation
			want = 1
		}
		if got := warnings(); got != want {
			t.Fatalf("after %s (call %d): %d WARN lines, want %d:\n%s", op, i, got, want, log.String())
		}
	}
	if !strings.Contains(log.String(), "level=WARN") || !strings.Contains(log.String(), "object_uri="+missing) {
		t.Fatalf("WARN does not name the object: %s", log.String())
	}
}

// imggate review 2: for an account whose replayed image the provider
// refused, the host leaves the object unread and marks the block, so the
// adapter's note names provider_refused_replay instead of bytes_missing.
func TestRefusedAccountMarksGeneratedImageWithheld(t *testing.T) {
	authority, adapter, _, request := unreadTestSetup(t)
	authority.imageReplayRefused.Store(seam.OpaqueID("acct-openai"), true)
	uri := "gormlin-objects://sha256/ef/01/ef01" + strings.Repeat("0", 60)
	hydrated, _, err := authority.hydrateImages(context.Background(), adapter, request("op-1", uri, 4096), false)
	if err != nil {
		t.Fatal(err)
	}
	block := hydrated.History.Entries[0].Response.Blocks[0]
	if _, _, reason, ok := provider.GeneratedImageBytes(block, 1<<20); ok || reason != provider.ReplayProviderRefused {
		t.Fatalf("ok=%v reason=%q data=%s", ok, reason, block.Data)
	}
}
