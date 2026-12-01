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

func unreadTestSetup(t *testing.T, reader ImageObjectReader) (*Authority, seam.ProviderAdapter, *bytes.Buffer, func(op seam.OpaqueID, uri string, size int64) seam.DispatchRequest) {
	t.Helper()
	store := objects.Store{Root: t.TempDir()}
	if reader == nil {
		reader = store
	}
	binding := seam.BindingCoordinate{ModelBindingID: "mb-openai", AccountID: "acct-openai", RouteInstanceID: "route-openai",
		RouteTypeID: openai.RouteType, VendorModelID: "gpt-6-luna", ExecutionMode: seam.ExecutionModeOrdinary}
	adapter, err := openai.NewAdapter(binding, "https://api.openai.com", &http.Client{}, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	authority := New(Config{Store: newFakeStore(), Classifier: fakeClassifier{}, ImageObjects: reader, MediaObjects: store,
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

// imggate review 2: for an account whose replayed image the provider
// refused, the host leaves the object unread and marks the block, so the
// adapter's note names provider_refused_replay instead of bytes_missing.
func TestRefusedAccountMarksGeneratedImageWithheld(t *testing.T) {
	authority, adapter, _, request := unreadTestSetup(t, nil)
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
