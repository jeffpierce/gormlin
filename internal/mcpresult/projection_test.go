package mcpresult

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/untrustedcontent"
)

func TestMCPProjection(t *testing.T) {
	large := strings.Repeat("x", 100<<10)
	mapper := Mapper{Objects: objects.Store{Root: t.TempDir()}}
	for _, tc := range []struct {
		name, raw string
		frames    int
		read      bool
	}{
		{"short", `{"content":[{"type":"text","text":"hello"}]}`, 1, false},
		{"reserved", `{"content":[{"type":"text","text":"hello"}],"_meta":{"io.modelcontextprotocol/serverInfo":"reserved-key"}}`, 1, false},
		{"mixed", `{"_meta":{"io.modelcontextprotocol/x":"reserved-key","private":"other-key"}}`, 1, false},
		{"equal", `{"structuredContent":{"n":9007199254740993,"x":1},"content":[{"type":"text","text":"{ \"x\":1,\"n\":9007199254740993}"}]}`, 1, false},
		{"equal before attachment", `{"structuredContent":{"n":"` + large + `"},"content":[{"type":"text","text":"{\"n\":\"` + large + `\"}"}]}`, 1, false},
		{"unequal", `{"structuredContent":{"n":9007199254740993},"content":[{"type":"text","text":"{\"n\":9007199254740992}"}]}`, 2, false},
		// jsonsame compares decoded values: the last member wins, but the
		// retained result must still contain both members in wire order.
		{"duplicate keys", `{"structuredContent":{"n":1},"content":[{"type":"text","text":"{\"n\":2,\"n\":1}"}]}`, 1, false},
		{"different final member", `{"structuredContent":{"n":1},"content":[{"type":"text","text":"{\"n\":1,\"n\":2}"}]}`, 2, false},
		{"attachment", `{"content":[{"type":"text","text":"` + strings.Repeat("a", inlineBytes) + `"}]}`, 1, true},
		{"image", `{"content":[{"type":"image","data":"YQ==","mimeType":"image/png"}]}`, 0, true},
		{"opaque", `{"content":[{"type":"unknown"}]}`, 1, true},
		{"display", `{"content":[{"type":"text","text":"hello","description":"` + strings.Repeat("a", 4097) + `"}]}`, 1, true},
		{"retained", `{"structuredContent":{"n":"` + strings.Repeat("a", inlineBytes) + `"}}`, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mapped, err := mapper.Map(context.Background(), seam.MCPCallResult{Server: "demo", Tool: "lookup", Result: json.RawMessage(tc.raw)})
			if err != nil {
				t.Fatal(err)
			}
			r := mapped.Canonical
			text := provider.ToolResultText(*r)
			if r.OriginalResult == nil || !strings.Contains(mapped.Content, "original_result") || strings.Contains(tc.raw, "reserved-key") && !strings.Contains(mapped.Content, "reserved-key") {
				t.Fatal("operator details missing")
			}
			if strings.Contains(text, "Tool metadata") || strings.Contains(text, "reserved-key") || strings.Count(text, "SECURITY FRAME") != tc.frames || !strings.Contains(text, untrustedcontent.Notice) {
				t.Error("wrong frames or host metadata")
			}
			if tc.name == "duplicate keys" {
				original, err := mapper.Read(context.Background(), seam.ToolResultReadRequest{Artifact: *r.OriginalResult, MaxBytes: inlineBytes})
				if err != nil || !strings.Contains(original.Text, tc.raw) || !strings.Contains(text, `{"n":1}`) {
					t.Fatalf("lost original members or projected value: %v", err)
				}
			}
			if tc.name == "mixed" && !strings.Contains(text, "other-key") {
				t.Error("lost nonreserved metadata")
			}
			if tc.name == "short" && text != r.Content.Blocks[0].Text {
				t.Error("not just the frame")
			}
			want := 0
			if tc.read {
				want = 1
			}
			if strings.Count(text, r.OriginalResult.URI) != want || strings.Count(text, "Read more with mcp.read_result") != want {
				t.Error("wrong retrieval count")
			}
		})
	}
}

func TestMCPMixedNotice(t *testing.T) {
	mapper := Mapper{Objects: objects.Store{Root: t.TempDir()}}
	for _, block := range []string{
		`{"type":"resource_link","uri":"demo://remote","name":"label"}`,
		`{"type":"document","data":"YQ==","name":"remote.pdf","mimeType":"application/pdf"}`,
		`{"type":"audio","data":"YQ==","mimeType":"audio/wav"}`,
		`{"type":"image","data":"YQ==","mimeType":"image/png"}`,
		`{"type":"resource","resource":{"uri":"demo://remote","text":"body"}}`,
		`{"type":"text","text":"more","name":"remote"}`,
		`{"type":"text","text":"more","annotations":{"priority":0.5}}`,
		`{"type":"resource","resource":{"text":"body","mimeType":"text/plain"}}`,
	} {
		mapped, err := mapper.Map(context.Background(), seam.MCPCallResult{Result: json.RawMessage(`{"content":[{"type":"text","text":"ok"},` + block + `]}`)})
		if err != nil {
			t.Fatal(err)
		}
		r := mapped.Canonical
		supplement := provider.ToolResultSupplement(r.StructuredContent, r.Metadata, r.OriginalResult)
		if !strings.Contains(supplement, untrustedcontent.Notice) || strings.Count(supplement, "mcp.read_result") != 1 {
			t.Errorf("missing result notice or pointer for %s", block)
		}
	}
}

func TestMCPDedupMetadata(t *testing.T) {
	mapper := Mapper{Objects: objects.Store{Root: t.TempDir()}}
	mapped, err := mapper.Map(context.Background(), seam.MCPCallResult{Result: json.RawMessage(`{"structuredContent":{"x":1},"content":[{"type":"text","text":"{\"x\":1}","description":"distinct"}]}`)})
	if err != nil {
		t.Fatal(err)
	}
	text := provider.ToolResultText(*mapped.Canonical)
	if strings.Count(text, "SECURITY FRAME") != 1 || strings.Count(text, "mcp.read_result") != 1 {
		t.Error("expected one JSON frame and a pointer for the omitted description")
	}
}
