package message

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/provider/openai"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The host reads and budgets only the generated images the selected adapter
// sends back as media: on a model whose recorded capabilities take images,
// every earlier generated image whatever made it (Jeff, 2026-12-01 "Go with
// A"); on a model with unknown support, none. A history image whose object is
// missing never refuses the turn: it stays a reference and the adapter sends
// the note (bytes_missing), and the log says so.
func TestGeneratedImageHydrationFollowsTheAdapterPerBlock(t *testing.T) {
	store := objects.Store{Root: t.TempDir()}
	own, err := store.Put(context.Background(), witnessPNG(t), "image/png")
	if err != nil {
		t.Fatal(err)
	}
	binding := seam.BindingCoordinate{ModelBindingID: "mb-openai", AccountID: "acct-openai", RouteInstanceID: "route-openai",
		RouteTypeID: openai.RouteType, VendorModelID: "gpt-6-luna", ExecutionMode: seam.ExecutionModeOrdinary}
	adapter, err := openai.NewAdapter(binding, "https://api.openai.com", &http.Client{}, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	missing := "gormlin-objects://sha256/ab/cd/abcd" + strings.Repeat("0", 60)
	image := func(uri string, size int64, item string, media seam.GeneratedMedia) seam.ContentBlock {
		return seam.ContentBlock{Type: seam.ContentBlockImage, URI: uri, Size: size, MediaType: "image/png", ProviderItemID: item, Generated: &media}
	}
	response := &seam.Content{Blocks: []seam.ContentBlock{
		image((objects.Store{}).URI(own), own.Size, "ig_sol", seam.GeneratedMedia{Tool: seam.GeneratedToolOpenAIImageGeneration,
			RouteTypeID: openai.RouteType, AccountID: "acct-openai", Model: "gpt-6.2-sol"}),
		image(missing, 4096, "", seam.GeneratedMedia{Tool: seam.GeneratedToolGeminiInlineData, AccountID: "acct-gemini", Model: "gemini-3.1-flash-image"}),
	}}
	for _, modalities := range [][]string{{"text", "image"}, nil} {
		req := seam.DispatchRequest{Binding: binding,
			History: seam.Transcript{Entries: []seam.TranscriptEntry{{Input: seam.TextContent("draw"), Response: response}}},
			Command: seam.SendCommand{Input: seam.TextContent("again")}}
		if modalities != nil {
			req.RouteModel = &seam.RouteModelCoordinate{Capabilities: &seam.ModelCapabilities{InputModalities: modalities}}
		}
		var log bytes.Buffer
		authority := New(Config{Store: newFakeStore(), Classifier: fakeClassifier{}, ImageObjects: store, MediaObjects: store,
			Logger: slog.New(slog.NewTextHandler(&log, nil))})
		t.Cleanup(authority.Close)
		hydrated, _, err := authority.hydrateImages(context.Background(), adapter, req, false)
		if err != nil {
			t.Fatalf("modalities %v: a history image must never refuse the turn: %v", modalities, err)
		}
		blocks := hydrated.History.Entries[0].Response.Blocks
		takesImages := modalities != nil
		if (len(blocks[0].Data) != 0) != takesImages || len(blocks[1].Data) != 0 {
			t.Fatalf("modalities %v: hydrated sol=%d missing-gemini=%d bytes", modalities, len(blocks[0].Data), len(blocks[1].Data))
		}
		if takesImages != strings.Contains(log.String(), "unread_images=1") {
			t.Fatalf("modalities %v: unread history image not logged as expected: %s", modalities, log.String())
		}
		if len(response.Blocks[0].Data) != 0 {
			t.Fatal("hydration must work on a detached copy, never the canonical transcript")
		}
	}
}
func TestChildResultImagesBecomeMediaOrANoteWithoutRefusingParent(t *testing.T) {
	missing := "gormlin-objects://sha256/aa/aa/" + strings.Repeat("a", 64)
	makeRequest := func() seam.DispatchRequest {
		image := seam.ContentBlock{Type: seam.ContentBlockImage, URI: missing, MediaType: "image/png", Size: 4096,
			Generated: &seam.GeneratedMedia{Tool: seam.GeneratedToolGeminiInlineData, AccountID: "acct-image",
				Model: "gemini-3.1-flash-image", SourceOperationID: "subagent-operation"}}
		toolResult := &seam.ToolResult{ToolCallID: "status-call", Content: seam.Content{Blocks: []seam.ContentBlock{image}}}
		return seam.DispatchRequest{Binding: seam.BindingCoordinate{VendorModelID: "parent-model"},
			Command: seam.SendCommand{Envelope: seam.Envelope{OperationID: "parent-operation"}, Input: seam.Content{Blocks: []seam.ContentBlock{{
				Type: seam.ContentBlockToolResult, ToolResult: toolResult,
			}}}}}
	}

	for _, test := range []struct {
		name      string
		adapter   seam.ProviderAdapter
		wantReads int
		wantCause string
		wantText  string
	}{
		{name: "route note", adapter: &toolImagesAsTextAdapter{fakeAdapter: &fakeAdapter{}}, wantCause: "route_does_not_deliver_tool_images", wantText: "image generated earlier"},
		{name: "missing object", adapter: &imageCapableAdapter{fakeAdapter: &fakeAdapter{}}, wantReads: 1, wantCause: "reference_unavailable", wantText: "stored copy could not be read"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var log bytes.Buffer
			reader := &countingImageReader{reader: &objects.Store{Root: t.TempDir()}}
			authority := New(Config{Store: newFakeStore(), Classifier: fakeClassifier{}, ImageObjects: reader,
				Logger: slog.New(slog.NewTextHandler(&log, nil))})
			t.Cleanup(authority.Close)
			got, _, err := authority.hydrateImages(context.Background(), test.adapter, makeRequest(), false)
			if err != nil {
				t.Fatalf("child image refused the parent turn: %v", err)
			}
			blocks := got.Command.Input.Blocks[0].ToolResult.Content.Blocks
			if len(blocks) != 1 || blocks[0].Type != seam.ContentBlockText || !strings.Contains(blocks[0].Text, test.wantText) {
				t.Fatalf("child image did not reach the model as a named media note: %+v", blocks)
			}
			if reader.calls != test.wantReads {
				t.Fatalf("object reads=%d, want %d", reader.calls, test.wantReads)
			}
			for _, field := range []string{"child result images projected", "operation_id=parent-operation", "child_operation_id=subagent-operation",
				"image_count=1", "bytes=0", "reference_size_bytes=4096", "delivery_mode=note", "cause=" + test.wantCause} {
				if !strings.Contains(log.String(), field) {
					t.Errorf("projection receipt missing %q: %s", field, log.String())
				}
			}
		})
	}
}

func TestSequenceZeroInboxChildImageDoesNotRefuseTextOnlyParentTurn(t *testing.T) {
	image := seam.ContentBlock{Type: seam.ContentBlockImage,
		URI:       "gormlin-objects://sha256/aa/aa/" + strings.Repeat("a", 64),
		MediaType: "image/png", Size: 4096, Filename: "child.png",
		Generated: &seam.GeneratedMedia{Tool: seam.GeneratedToolGeminiInlineData,
			Model: "gemini-image", SourceOperationID: "subagent-operation"}}
	content := seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: "Child report."}, image}}
	item := seam.InboxItem{ItemID: "child-result", Origin: "child_result", Content: content}
	request := seam.DispatchRequest{Binding: seam.BindingCoordinate{VendorModelID: "parent-text-model"},
		Command:      seam.SendCommand{Envelope: seam.Envelope{OperationID: "parent-operation"}, Input: content, InboxBatch: []seam.InboxItem{item}},
		WorkingTurns: &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{{Sequence: 0, Role: seam.WorkingTurnUser, Content: content}}}}
	var log bytes.Buffer
	authority := New(Config{Store: newFakeStore(), Classifier: fakeClassifier{}, Logger: slog.New(slog.NewTextHandler(&log, nil))})
	t.Cleanup(authority.Close)
	got, _, err := authority.hydrateImages(context.Background(), &fakeAdapter{}, request, false)
	if err != nil {
		t.Fatalf("sequence-zero inbox child image refused the parent turn: %v", err)
	}
	blocks := got.WorkingTurns.Turns[0].Content.Blocks
	if len(blocks) != 2 || blocks[1].Type != seam.ContentBlockText || !strings.Contains(blocks[1].Text, "image generated earlier") {
		t.Fatalf("parent request did not contain the child image note: %+v", blocks)
	}
	for _, field := range []string{"delivery_mode=note", "cause=route_does_not_deliver_tool_images", "bytes=0", "reference_size_bytes=4096"} {
		if !strings.Contains(log.String(), field) {
			t.Errorf("child-image projection receipt missing %q: %s", field, log.String())
		}
	}
}

func TestChildResultImageIsHydratedWhenParentRouteDeliversImages(t *testing.T) {
	store, ref, data, image := imageFixture(t)
	image.Generated = &seam.GeneratedMedia{Tool: seam.GeneratedToolOpenAIImageGeneration,
		AccountID: "acct-image", Model: "parent-chat", Generator: "gpt-image-2", SourceOperationID: "subagent-operation"}
	toolResult := &seam.ToolResult{ToolCallID: "status-call", Content: seam.Content{Blocks: []seam.ContentBlock{image}}}
	request := seam.DispatchRequest{Binding: seam.BindingCoordinate{VendorModelID: "parent-model"},
		Command: seam.SendCommand{Envelope: seam.Envelope{OperationID: "parent-operation"}, Input: seam.Content{Blocks: []seam.ContentBlock{{
			Type: seam.ContentBlockToolResult, ToolResult: toolResult,
		}}}}}
	var log bytes.Buffer
	authority := New(Config{Store: newFakeStore(), Classifier: fakeClassifier{}, ImageObjects: store,
		Logger: slog.New(slog.NewTextHandler(&log, nil))})
	t.Cleanup(authority.Close)
	hydrated, _, err := authority.hydrateImages(context.Background(), &imageCapableAdapter{fakeAdapter: &fakeAdapter{}}, request, false)
	if err != nil {
		t.Fatalf("child image delivery failed instead of becoming a parent image or note: %v", err)
	}
	got := hydrated.Command.Input.Blocks[0].ToolResult.Content.Blocks[0]
	assertHydratedImage(t, got, image, data)
	if ref.Size <= 0 || !strings.Contains(log.String(), "child result images projected") ||
		!strings.Contains(log.String(), "delivery_mode=image") || !strings.Contains(log.String(), "bytes="+fmt.Sprint(ref.Size)) {
		t.Fatalf("hydration receipt does not identify the delivered child image: %s", log.String())
	}
}
