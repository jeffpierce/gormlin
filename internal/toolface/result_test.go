// ported from gormlin-app internal/mcp/server/result_test.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: the mapped value is W's tools.ToolResult rather than the
// quarry's interface{} union, so the nil / string / ImageResult / raw-map rows
// become the equivalent W shapes (a zero ToolResult, a TextResult, an
// ImageResult, and a JSONResult for the "tool returned a marshalled value"
// case). The reverse-direction MapContentBlocks round trip is not carried: W
// has no MCP client package to map back through, so the wire assertions are
// made directly on the marshalled bytes, which is what that row was actually
// protecting (a document must be the standard embedded-resource union, must not
// leak a local path, and must carry its provenance).
// divergences: see result.go's header — W's ToolResult has no
// StructuredContent, so the structuredContent envelope row is not carried.
package toolface

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/tools"
)

// TestResultToCallResult_Shapes covers the result-to-content-block mapping for
// every supported shape.
func TestResultToCallResult_Shapes(t *testing.T) {
	s := New(Options{})

	// An empty result is empty content, not an error.
	r := s.toolResultCallResult("t", tools.ToolResult{})
	if r.IsError || len(r.Content) != 0 {
		t.Errorf("empty result mapped wrong: %+v", r)
	}

	// An image result becomes an image block, base64 at the wire boundary.
	image := tools.ImageResult([]byte{0x89, 0x50}, "image/png")
	r = s.toolResultCallResult("t", image)
	if len(r.Content) != 1 || r.Content[0].Type != "image" {
		t.Fatalf("image result mapped wrong: %+v", r.Content)
	}
	if *r.Content[0].Data != base64.StdEncoding.EncodeToString([]byte{0x89, 0x50}) {
		t.Error("image data not base64-encoded at the wire boundary")
	}
	if *r.Content[0].MimeType != "image/png" {
		t.Errorf("image metadata lost: %+v", r.Content)
	}

	// A marshalled value becomes a text block carrying its JSON.
	jsonResult, err := tools.JSONResult(map[string]any{"count": 2})
	if err != nil {
		t.Fatal(err)
	}
	r = s.toolResultCallResult("t", jsonResult)
	if len(r.Content) != 1 || !strings.Contains(*r.Content[0].Text, `"count":2`) {
		t.Errorf("marshalled value not carried as JSON text: %+v", r.Content)
	}

	// The same path with angle brackets and an ampersand: the six-byte HTML
	// escapes bare json.Marshal would emit are the exact signature of the
	// defect this row exists to pin. A payload with no angle brackets (like
	// {"count":2} above) cannot detect it at all. For the ACTUAL wire bytes one
	// serialization step further, see writejson_wire_test.go.
	jsonResult, err = tools.JSONResult(map[string]any{"title": "Task <urgent> & important"})
	if err != nil {
		t.Fatal(err)
	}
	r = s.toolResultCallResult("t", jsonResult)
	if len(r.Content) != 1 || r.Content[0].Text == nil {
		t.Fatalf("raw value with angle brackets did not produce one text block: %+v", r.Content)
	}
	wire := *r.Content[0].Text
	if !strings.Contains(wire, "<urgent>") || !strings.Contains(wire, "&") {
		t.Errorf("wire payload lost the literal '<', '>', or '&': %q", wire)
	}
	for _, seq := range []string{"\\u003c", "\\u003e", "\\u0026"} {
		if strings.Contains(wire, seq) {
			t.Errorf("payload was HTML-escaped: found %q in %q", seq, wire)
		}
	}
}

// TestResultToCallResult_OrderedEnvelopeWire drives the mapping across JSON
// bytes: order survives, a document is the standard MCP embedded-resource union
// with a deterministic gormlin:// URI, and no local path leaks.
func TestResultToCallResult_OrderedEnvelopeWire(t *testing.T) {
	s := New(Options{})
	original := tools.ToolResult{
		Content: "before",
		Blocks: []tools.Block{
			{Type: "text", Text: "before"},
			{Type: "image", Data: []byte{1, 2}, MediaType: "image/png"},
			{Type: "image", Data: []byte{3, 4}, MediaType: "image/jpeg"},
			{Type: "audio", Data: []byte{5, 6}, MediaType: "audio/wav"},
			{Type: "document", Data: []byte{7, 8}, MediaType: "application/pdf"},
			{Type: "resource_link", URI: "ticketron://cards/GORM-ORDER-42", Filename: "card"},
		},
		IsError: true,
	}
	wired, err := json.Marshal(s.toolResultCallResult("mcp.call", original))
	if err != nil {
		t.Fatalf("marshal face result: %v", err)
	}
	if bytes.Contains(wired, []byte(`"type":"document"`)) || bytes.Contains(wired, []byte(`C:\\`)) {
		t.Fatalf("wire emitted a nonstandard document or local path: %s", wired)
	}
	var decoded ToolsCallResult
	if err := json.Unmarshal(wired, &decoded); err != nil {
		t.Fatalf("unmarshal wire result: %v", err)
	}
	if got, want := len(decoded.Content), 6; got != want {
		t.Fatalf("wire content count = %d, want %d: %s", got, want, wired)
	}
	if decoded.Content[3].Type != "audio" || decoded.Content[3].MimeType == nil || *decoded.Content[3].MimeType != "audio/wav" {
		t.Fatalf("audio did not use the standard MCP audio block: %+v", decoded.Content[3])
	}
	if decoded.Content[4].Type != "resource" || decoded.Content[4].Resource == nil ||
		decoded.Content[4].Resource.URI != "gormlin://tool-result/document/mcp.call/4" {
		t.Fatalf("document did not become a deterministic embedded resource: %+v", decoded.Content[4])
	}
	if !bytes.Contains(decoded.Content[4].Resource.Meta, []byte(`"gormlin.blockType":"document"`)) {
		t.Errorf("document provenance not recorded on the embedded resource: %s", decoded.Content[4].Resource.Meta)
	}
	if !decoded.IsError {
		t.Errorf("isError lost at the wire boundary: %+v", decoded)
	}
	// Binary content survives base64 unchanged and in order.
	for index, want := range [][]byte{{1, 2}, {3, 4}, {5, 6}} {
		got, decodeErr := base64.StdEncoding.DecodeString(*decoded.Content[index+1].Data)
		if decodeErr != nil || !bytes.Equal(got, want) {
			t.Errorf("binary content changed or reordered at %d: %v (%v)", index+1, got, decodeErr)
		}
	}
}

// TestResultToCallResult_AllApprovedBlockKinds establishes the exact MCP
// representation selected for every kind the contract admits. Resource metadata
// is a resource_link while embedded resource and document are standard
// `type:"resource"` blocks; neither is flattened into text.
func TestResultToCallResult_AllApprovedBlockKinds(t *testing.T) {
	s := New(Options{})
	result := s.toolResultCallResult("mcp.call", tools.ToolResult{Blocks: []tools.Block{
		{Type: "text", Text: "text"},
		{Type: "image", Data: []byte{1}, MediaType: "image/png"},
		{Type: "audio", Data: []byte{2}, MediaType: "audio/wav"},
		{Type: "document", Text: "document", MediaType: "text/plain"},
		{Type: "resource", URI: "ticketron://resource/1", Filename: "resource"},
		{Type: "embedded_resource", Text: "embedded", URI: "ticketron://embedded/1", MediaType: "text/plain"},
		{Type: "resource_link", URI: "ticketron://link/1", Filename: "link"},
	}})
	if got, want := len(result.Content), 7; got != want {
		t.Fatalf("MCP content = %d, want %d: %+v", got, want, result.Content)
	}
	for index, want := range []string{"text", "image", "audio", "resource", "resource_link", "resource", "resource_link"} {
		if got := result.Content[index].Type; got != want {
			t.Errorf("MCP Content[%d].Type = %q, want %q", index, got, want)
		}
	}
	for _, index := range []int{3, 5} {
		if result.Content[index].Resource == nil {
			t.Errorf("MCP Content[%d] is not an embedded resource: %+v", index, result.Content[index])
		}
	}
}

// TestClampText_TruncatesWithNote verifies the budget kicks in with an
// explanatory note and never splits UTF-8.
func TestClampText_TruncatesWithNote(t *testing.T) {
	s := New(Options{Name: "gormlin-palace", MaxResultChars: 100})

	short := "fits fine"
	if got := s.clampText("t", short); got != short {
		t.Errorf("under-budget text modified: %q", got)
	}

	long := strings.Repeat("é", 200) // 2 bytes per rune: forces a boundary decision at the cut
	got := s.clampText("t", long)
	if !strings.Contains(got, "result truncated") {
		t.Error("truncation note missing")
	}
	body := got[:strings.Index(got, "\n\n[")]
	if len(body) > 100 {
		t.Errorf("clamped body exceeds budget: %d bytes", len(body))
	}
	for _, r := range body {
		if r == '\uFFFD' {
			t.Fatal("clamp split a UTF-8 sequence")
		}
	}
}

// TestTrimDescription covers the paragraph/line/hard-cut fallback ladder of the
// utility kept for a real, cited external limit — and deliberately not used to
// trim a served description.
func TestTrimDescription(t *testing.T) {
	if got := TrimDescription("short", 100); got != "short" {
		t.Errorf("short description modified: %q", got)
	}

	para := strings.Repeat("x", 60) + "\n\n" + strings.Repeat("y", 60)
	if got := TrimDescription(para, 100); got != strings.Repeat("x", 60) {
		t.Errorf("paragraph-boundary trim wrong: %d bytes", len(got))
	}

	early := "ab\n\n" + strings.Repeat("z", 300)
	got := TrimDescription(early, 100)
	if len(got) == 2 {
		t.Error("threw away nearly the whole budget for a tiny first paragraph")
	}
	if len(got) > 100 {
		t.Errorf("trim exceeds budget: %d bytes", len(got))
	}

	utf8Heavy := strings.Repeat("日", 100) // 3 bytes each
	got = TrimDescription(utf8Heavy, 100)
	if len(got) > 100 {
		t.Errorf("hard cut exceeds budget: %d", len(got))
	}
	for _, r := range got {
		if r == '\uFFFD' {
			t.Fatal("hard cut split a UTF-8 sequence")
		}
	}
}

// marshalNoEscape is result_clamp.go's helper for a value that must not be
// HTML-escaped; it has one caller shape and this row keeps it honest.
func TestMarshalNoEscape(t *testing.T) {
	got, err := marshalNoEscape(map[string]string{"t": "a<b>&c"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "\\u003c") || !strings.Contains(got, "a<b>&c") {
		t.Errorf("marshalNoEscape escaped its payload: %q", got)
	}
	if strings.HasSuffix(got, "\n") {
		t.Errorf("marshalNoEscape kept Encode's trailing newline: %q", got)
	}
}
