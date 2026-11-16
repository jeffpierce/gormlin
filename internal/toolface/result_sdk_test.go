package toolface

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/tools"
)

func decodeGeneric(t *testing.T, v any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	return out
}

// sdkMatchesToday asserts the SDK mapping decodes to the same generic JSON as
// the hand-written mapping for the same input.
func sdkMatchesToday(t *testing.T, s *Server, in tools.ToolResult) map[string]any {
	t.Helper()
	got, err := s.sdkCallResult("mcp.call", in)
	if err != nil {
		t.Fatal(err)
	}
	gotJSON := decodeGeneric(t, got)
	want := decodeGeneric(t, s.toolResultCallResult("mcp.call", in))
	if !reflect.DeepEqual(gotJSON, want) {
		t.Fatalf("sdk result differs from today's mapping\n got: %v\nwant: %v", gotJSON, want)
	}
	return gotJSON
}

func TestSDKCallResult_EveryBlockKind(t *testing.T) {
	s := New(Options{})
	sdkMatchesToday(t, s, tools.ToolResult{Blocks: []tools.Block{
		{Type: "text", Text: "text"},
		{Type: "json", Text: `{"a":1}`},
		{Type: "json", Data: []byte(`{"b":2}`)},
		{Type: "image", Data: []byte{1, 2, 3}, MediaType: "image/jpeg"},
		{Type: "image", Data: []byte{9}},
		{Type: "audio", Data: []byte{4, 5}, MediaType: "audio/wav"},
		{Type: "document", Data: []byte{7, 8}, MediaType: "application/pdf"},
		{Type: "document", Text: "doc text", MediaType: "text/plain"},
		{Type: "embedded_resource", Text: "embedded", URI: "x://e/1", MediaType: "text/plain"},
		{Type: "embedded_resource", Data: []byte{6}, MediaType: "application/octet-stream"},
		{Type: "resource", URI: "x://r/1", Filename: "r", MediaType: "text/plain", Size: 12},
		{Type: "resource_link"},
		{Type: "mystery"},
	}})
	sdkMatchesToday(t, s, tools.ToolResult{})
	sdkMatchesToday(t, s, tools.ToolResult{Content: "only content"})
}

func TestSDKCallResult_DocumentMarkerAndRawBytes(t *testing.T) {
	s := New(Options{})
	got := sdkMatchesToday(t, s, tools.ToolResult{Blocks: []tools.Block{
		{Type: "document", Data: []byte{7, 8}, MediaType: "application/pdf"},
		{Type: "image", Data: []byte{1, 2}, MediaType: "image/png"},
	}})
	content := got["content"].([]any)
	res := content[0].(map[string]any)["resource"].(map[string]any)
	if res["_meta"].(map[string]any)["gormlin.blockType"] != "document" {
		t.Errorf("document marker missing: %v", res)
	}
	if res["uri"] != "gormlin://tool-result/document/mcp.call/0" || res["blob"] != "Bwg=" {
		t.Errorf("document resource wrong: %v", res)
	}
	if content[1].(map[string]any)["data"] != "AQI=" {
		t.Errorf("image bytes double-encoded: %v", content[1])
	}
}

func TestSDKCallResult_Error(t *testing.T) {
	s := New(Options{Name: "gormlin-palace"})
	got := sdkMatchesToday(t, s, tools.ToolResult{
		Blocks: []tools.Block{{Type: "text", Text: "[E_BAD] gormlin-palace: nope"}}, IsError: true,
	})
	if got["isError"] != true {
		t.Errorf("isError lost: %v", got)
	}
}

func TestSDKCallResult_ClampAndSpill(t *testing.T) {
	long := tools.ToolResult{Blocks: []tools.Block{{Type: "text", Text: strings.Repeat("é", 200)}}}
	clamped := New(Options{Name: "gormlin-palace", MaxResultChars: 100})
	sdkMatchesToday(t, clamped, long)

	dir := t.TempDir()
	spilled := New(Options{Name: "gormlin-palace", MaxResultChars: 100, SpillDir: dir})
	got, err := spilled.sdkCallResult("mcp.call", long)
	if err != nil {
		t.Fatal(err)
	}
	text := decodeGeneric(t, got)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(text, "was saved to "+dir) {
		t.Errorf("spill notice missing: %q", text)
	}
}

// Accepted differences: HTML characters decode identically; an empty text
// resource loses its text member.
func TestSDKCallResult_AcceptedDifferences(t *testing.T) {
	s := New(Options{})
	got, err := s.sdkCallResult("t", tools.ToolResult{Blocks: []tools.Block{
		{Type: "text", Text: "a <b> & c"},
		{Type: "embedded_resource", URI: "x://e"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	content := decodeGeneric(t, got)["content"].([]any)
	if content[0].(map[string]any)["text"] != "a <b> & c" {
		t.Errorf("decoded text differs: %v", content[0])
	}
	if _, has := content[1].(map[string]any)["resource"].(map[string]any)["text"]; has {
		t.Errorf("empty text resource unexpectedly kept text")
	}
}
