package message

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type imageCapableAdapter struct{ *fakeAdapter }

func (*imageCapableAdapter) SupportsImageInput() bool { return true }

// textOnlyModelAdapter declares the Ollama shape for a model whose retained
// facts say text only: the route carries images, this model takes none.
type textOnlyModelAdapter struct{ *fakeAdapter }

func (*textOnlyModelAdapter) SupportsImageInput() bool                        { return true }
func (*textOnlyModelAdapter) SupportsImageInputFor(seam.DispatchRequest) bool { return false }

type countingImageReader struct {
	reader ImageObjectReader
	calls  int
}

func (r *countingImageReader) Read(ctx context.Context, ref objects.Ref) ([]byte, error) {
	r.calls++
	return r.reader.Read(ctx, ref)
}

func imageFixture(t *testing.T) (*objects.Store, objects.Ref, []byte, seam.ContentBlock) {
	t.Helper()
	data, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+aX1sAAAAASUVORK5CYII=")
	if err != nil {
		t.Fatal(err)
	}
	store := &objects.Store{Root: filepath.Join(t.TempDir(), "objects")}
	ref, err := store.Put(context.Background(), data, "image/png")
	if err != nil {
		t.Fatal(err)
	}
	return store, ref, data, seam.ContentBlock{
		Type: seam.ContentBlockImage, URI: store.URI(ref), MediaType: ref.MediaType,
		Size: ref.Size, Filename: "saved.png",
	}
}

func imageWireJSON(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func assertHydratedImage(t *testing.T, got, original seam.ContentBlock, want []byte) {
	t.Helper()
	var wire struct {
		Encoding string `json:"encoding"`
		Data     string `json:"data"`
	}
	if err := json.Unmarshal(got.Data, &wire); err != nil {
		t.Fatal(err)
	}
	decoded, err := base64.StdEncoding.DecodeString(wire.Data)
	if err != nil || wire.Encoding != "base64" || !bytes.Equal(decoded, want) {
		t.Fatal("hydrated wire does not contain the exact saved object bytes")
	}
	got.Data = nil
	if !bytes.Equal(imageWireJSON(t, got), imageWireJSON(t, original)) {
		t.Fatal("hydration changed image identity or metadata")
	}
}

func TestHydrateImagesPreservesCanonicalNestedAndHistoricalContent(t *testing.T) {
	store, _, data, image := imageFixture(t)
	leaf := seam.Content{Blocks: []seam.ContentBlock{
		{Type: seam.ContentBlockText, Text: "before"}, image,
		{Type: seam.ContentBlockText, Text: "after"},
	}}
	inner := &seam.ToolResult{ToolCallID: "inner", Content: leaf}
	outer := &seam.ToolResult{ToolCallID: "outer", Content: seam.Content{Blocks: []seam.ContentBlock{
		{Type: seam.ContentBlockToolResult, ToolResult: inner},
	}}}
	response := leaf // Deliberately shares the same canonical leaf backing slice.
	req := seam.DispatchRequest{
		Command: seam.SendCommand{Input: seam.Content{Blocks: []seam.ContentBlock{
			{Type: seam.ContentBlockToolResult, ToolResult: outer},
		}}},
		History: seam.Transcript{Entries: []seam.TranscriptEntry{{
			MessageID: "historical", Input: leaf, Response: &response,
			Outcome: seam.OutcomeCompleted,
		}}},
	}
	before := imageWireJSON(t, req)
	reader := &countingImageReader{reader: store}
	a := &Authority{imageObjects: reader}
	got, _, err := a.hydrateImages(context.Background(), &imageCapableAdapter{}, req, false)
	if err != nil {
		t.Fatal(err)
	}
	if reader.calls != 3 {
		t.Fatalf("resolved %d images, want nested tool result plus historical input and response", reader.calls)
	}
	if !bytes.Equal(before, imageWireJSON(t, req)) {
		t.Fatal("hydration mutated canonical content")
	}
	gotOuter := got.Command.Input.Blocks[0].ToolResult
	gotInner := gotOuter.Content.Blocks[0].ToolResult
	gotEntry := &got.History.Entries[0]
	if &got.Command.Input.Blocks[0] == &req.Command.Input.Blocks[0] ||
		gotOuter == outer || &gotOuter.Content.Blocks[0] == &outer.Content.Blocks[0] ||
		gotInner == inner || &gotInner.Content.Blocks[0] == &leaf.Blocks[0] ||
		gotEntry == &req.History.Entries[0] || gotEntry.Response == &response ||
		&gotEntry.Input.Blocks[0] == &leaf.Blocks[0] ||
		&gotEntry.Response.Blocks[0] == &response.Blocks[0] {
		t.Fatal("hydrated traversal retained a canonical mutable container")
	}
	for _, content := range []seam.Content{gotInner.Content, gotEntry.Input, *gotEntry.Response} {
		if len(content.Blocks) != 3 || content.Blocks[0].Text != "before" || content.Blocks[2].Text != "after" {
			t.Fatal("ordered mixed content changed")
		}
		assertHydratedImage(t, content.Blocks[1], image, data)
		content.Blocks[0].Text = "transient mutation"
		content.Blocks[1].Data[0] = ' '
	}
	gotOuter.ToolCallID = "transient"
	gotInner.ToolCallID = "transient"
	gotEntry.MessageID = "transient"
	if !bytes.Equal(before, imageWireJSON(t, req)) {
		t.Fatal("mutating transient containers leaked into canonical content")
	}
}

func TestHydrateImagesPreparesDetachedNativeToolReply(t *testing.T) {
	store, _, data, image := imageFixture(t)
	control := &seam.HostToolControl{}
	result := seam.ToolResult{Content: seam.Content{Blocks: []seam.ContentBlock{
		{Type: seam.ContentBlockText, Text: "captured"}, image,
	}}}
	before := imageWireJSON(t, result)
	a := &Authority{imageObjects: store}
	req, _, err := a.hydrateImages(context.Background(), &imageCapableAdapter{}, seam.DispatchRequest{HostTools: control}, false)
	if err != nil || req.HostTools.HydrateImages == nil {
		t.Fatalf("native tool image projection was not installed: %v", err)
	}
	prepared, err := req.HostTools.HydrateImages(context.Background(), result)
	if err != nil || len(prepared.Content.Blocks) != 2 {
		t.Fatalf("native tool reply hydration = %#v, %v", prepared, err)
	}
	assertHydratedImage(t, prepared.Content.Blocks[1], image, data)
	if !bytes.Equal(before, imageWireJSON(t, result)) {
		t.Fatal("provider-facing tool hydration mutated canonical result")
	}
}

func TestImageObjectFailureRejectsBeforeProviderDispatch(t *testing.T) {
	for _, code := range []string{objects.CodeMissing, objects.CodeCorrupt} {
		t.Run(code, func(t *testing.T) {
			store, ref, data, image := imageFixture(t)
			path, err := store.Path(ref)
			if err != nil {
				t.Fatal(err)
			}
			if code == objects.CodeMissing {
				err = os.Remove(path)
			} else {
				data[0] ^= 0xff // Same length, wrong digest: size alone cannot qualify it.
				err = os.WriteFile(path, data, 0600)
			}
			if err != nil {
				t.Fatal(err)
			}
			adapter := &imageCapableAdapter{fakeAdapter: &fakeAdapter{bindingID: testBindingID}}
			a := &Authority{imageObjects: store, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
			req := seam.DispatchRequest{Command: seam.SendCommand{Input: seam.Content{Blocks: []seam.ContentBlock{image}}}}
			before := imageWireJSON(t, req)
			outcome, err := a.dispatchWithUsage(context.Background(), &dispatchJob{op: &opState{}}, adapter, req, nil)
			var objectErr *objects.Error
			if !errors.As(err, &objectErr) || objectErr.Code != code {
				t.Fatalf("object failure = %v; want %s", err, code)
			}
			if outcome.Started == nil || *outcome.Started || outcome.Failure == nil ||
				outcome.Failure.Code != "ERR-IMAGE-OBJECT-UNAVAILABLE" || adapter.callCount() != 0 {
				t.Fatal("object failure did not refuse before adapter dispatch")
			}
			if !bytes.Equal(before, imageWireJSON(t, req)) {
				t.Fatal("failed resolution mutated canonical content")
			}
		})
	}
}

// Protects the stuck-conversation failure: once an image is in history, a
// model that does not accept images still gets every later request, with each
// earlier image replaced by a placeholder naming the model and no object read.
// Only the newest message's own image is refused, by name, before dispatch.
func TestTextOnlyModelReplacesEarlierImagesAndRefusesOnlyNewestByName(t *testing.T) {
	store, _, _, image := imageFixture(t)
	reader := &countingImageReader{reader: store}
	adapter := &textOnlyModelAdapter{fakeAdapter: &fakeAdapter{bindingID: testBindingID}}
	a := &Authority{imageObjects: reader, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	response := seam.Content{Blocks: []seam.ContentBlock{image}}
	req := seam.DispatchRequest{
		Binding: seam.BindingCoordinate{VendorModelID: "qwen3:1.7b"},
		Command: seam.SendCommand{Input: seam.TextContent("new text-only input")},
		History: seam.Transcript{Entries: []seam.TranscriptEntry{{
			Input: seam.Content{Blocks: []seam.ContentBlock{image}}, Response: &response}}},
	}
	before := imageWireJSON(t, req)
	got, _, err := a.hydrateImages(context.Background(), adapter, req, false)
	if err != nil {
		t.Fatalf("earlier image on a text-only model refused the send: %v", err)
	}
	want := "\n[image omitted: qwen3:1.7b does not accept images; filename saved.png]\n"
	entry := got.History.Entries[0]
	if entry.Input.Blocks[0].Text != want || entry.Response.Blocks[0].Text != want || reader.calls != 0 {
		t.Fatalf("earlier images were not replaced by the model placeholder without reads: %+v reads=%d", entry, reader.calls)
	}
	if !bytes.Equal(before, imageWireJSON(t, req)) {
		t.Fatal("placeholder replay changed canonical request")
	}
	// A route that sends no images for any model says so, not that the model cannot see.
	got, _, err = a.hydrateImages(context.Background(), &fakeAdapter{bindingID: testBindingID}, req, false)
	if err != nil || got.History.Entries[0].Input.Blocks[0].Text !=
		"\n[image omitted: images are not sent to qwen3:1.7b on this route; filename saved.png]\n" {
		t.Fatalf("route-only placeholder = %+v, %v", got.History.Entries[0].Input, err)
	}

	req.Command.Input = seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: "look"}, image}}
	var refusal *imageRefusal
	err = admitImageInput(req.Command, adapter, req.Binding, nil)
	if !errors.As(err, &refusal) || refusal.reason != reasonImageInputNotAccepted {
		t.Fatalf("newest image on a text-only model at admission = %v; want image_input_not_accepted", err)
	}
	if typed := imageInputFailure(err); typed.Code != "ERR-INPUT-UNSUPPORTED" ||
		!strings.Contains(typed.Message, "Model 'qwen3:1.7b' does not accept images") {
		t.Fatalf("refusal is not named and actionable: %+v", typed)
	}
	outcome, err := a.dispatchWithUsage(context.Background(), &dispatchJob{op: &opState{}}, adapter, req, nil)
	if !errors.As(err, &refusal) || refusal.reason != reasonImageInputNotAccepted || outcome.Started == nil ||
		*outcome.Started || outcome.Failure == nil || outcome.Failure.UnderlyingCause.Reason != reasonImageInputNotAccepted {
		t.Fatalf("newest image at dispatch = %v %+v; want named pre-dispatch refusal", err, outcome.Failure)
	}
	// The terminal record keeps the named refusal through the pre-send step
	// (finishProviderDispatch) that used to replace it with a generic sentence.
	terminal, phase := classifyDispatchTerminal(outcome, err, nil, false)
	recorded := preflightDispatchFailure(err, dispatchCause(err, nil))
	if terminal != seam.OutcomeFailed || phase != seam.PhaseValidation || recorded.Code != "ERR-INPUT-UNSUPPORTED" ||
		recorded.Message != outcome.Failure.Message || !strings.Contains(recorded.Message, "Model 'qwen3:1.7b' does not accept images") {
		t.Fatalf("recorded terminal = %s/%s %+v; want the named model refusal", terminal, phase, recorded)
	}
	if reader.calls != 0 || adapter.callCount() != 0 {
		t.Fatal("refused image reached object resolver or provider adapter")
	}
}

func TestTextOnlyRouteProjectsVerifiedToolImageAsExplicitReference(t *testing.T) {
	store, _, _, image := imageFixture(t)
	reader := &countingImageReader{reader: store}
	result := &seam.ToolResult{ToolCallID: "call", Content: seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: "Screenshot saved."}, image}}}
	req := seam.DispatchRequest{Command: seam.SendCommand{Input: seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolResult, ToolResult: result}}}}}
	before := imageWireJSON(t, req)
	a := &Authority{imageObjects: reader}
	got, _, err := a.hydrateImages(context.Background(), &fakeAdapter{}, req, false)
	if err != nil {
		t.Fatal(err)
	}
	// The route never receives the bytes, so the object is not read: a saved
	// image that is unavailable cannot block a text-only route.
	projected := got.Command.Input.Blocks[0].ToolResult.Content.Blocks
	if reader.calls != 0 || len(projected) != 2 || projected[1].Type != seam.ContentBlockText ||
		!strings.Contains(projected[1].Text, "was not attached as media") || !strings.Contains(projected[1].Text, image.URI) {
		t.Fatalf("tool image was not projected as an explicit reference without reading its object: blocks=%+v reads=%d", projected, reader.calls)
	}
	if !bytes.Equal(before, imageWireJSON(t, req)) {
		t.Fatal("provider projection mutated canonical tool result or image artifact reference")
	}
}
