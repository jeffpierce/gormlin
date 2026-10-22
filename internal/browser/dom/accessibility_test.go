package dom

import (
	"fmt"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestParseAccessibilityReadPreservesComputedSemantics(t *testing.T) {
	context := seam.BrowserReadContext{BrowserID: 7, FrameID: "frame", RendererID: "renderer", ContextID: "context"}
	raw := []byte(`{"nodes":[{"nodeId":"1","role":{"value":"button"},"name":{"value":"Save"},"childIds":["2"],"properties":[{"name":"disabled","value":{"value":true}},{"name":"value","value":{"value":"secret"}}]},{"nodeId":"2","parentId":"1","ignored":true,"ignoredReasons":[{"name":"ariaHidden","value":{"value":true}}]}]}`)
	read, err := ParseAccessibilityRead(raw, context, "https://example.test/", "Example")
	if err != nil {
		t.Fatal(err)
	}
	if len(read.Nodes) != 2 || read.Nodes[0].Role != "button" || read.Nodes[0].Name != "Save" || read.Nodes[0].States["disabled"] != true || len(read.Nodes[0].States) != 1 {
		t.Fatalf("computed button semantics not preserved: %+v", read.Nodes)
	}
	if !read.Nodes[1].Ignored || read.Nodes[1].ParentID != "1" || len(read.Nodes[1].IgnoredReasons) != 1 {
		t.Fatalf("ignored node provenance not preserved: %+v", read.Nodes[1])
	}
}

// A real page's tree is megabytes (NPR: ~1,500 nodes at ~345 bytes each passed
// 512 KB and the read failed). It must come back as the advertised truncated
// prefix with the true source count, never as a size refusal.
func TestParseAccessibilityReadTruncatesRealSizeTree(t *testing.T) {
	context := seam.BrowserReadContext{BrowserID: 7, FrameID: "frame", RendererID: "renderer", ContextID: "context"}
	var raw strings.Builder
	raw.WriteString(`{"nodes":[`)
	for i := 0; i < 6000; i++ {
		if i > 0 {
			raw.WriteByte(',')
		}
		fmt.Fprintf(&raw, `{"nodeId":"%d","role":{"type":"role","value":"link"},"name":{"type":"computedString","value":"Story headline number %d with some words"},"childIds":["%d"],"properties":[{"name":"focusable","value":{"type":"booleanOrUndefined","value":true}}]}`, i+1, i, i+2)
	}
	raw.WriteString(`]}`)
	if raw.Len() <= 512*1024 {
		t.Fatalf("fixture is %d bytes; it must exceed the old 512 KB cap", raw.Len())
	}
	read, err := ParseAccessibilityRead([]byte(raw.String()), context, "https://example.test/", "Example")
	if err != nil {
		t.Fatal(err)
	}
	if !read.Truncated || read.TruncatedBy != axTruncatedNodeLimit || read.NodeCount != 6000 || len(read.Nodes) != axMaxNodes || read.Nodes[axMaxNodes-1].ID != "2000" {
		t.Fatalf("truncated=%v source=%d returned=%d", read.Truncated, read.NodeCount, len(read.Nodes))
	}
}

// A raw .txt/JSON view or a big <pre> log is one StaticText holding the whole
// page. Its name is clipped and the read stays inside the byte budget; many
// long names stop at the budget and say so.
func TestParseAccessibilityReadBoundsPageText(t *testing.T) {
	context := seam.BrowserReadContext{BrowserID: 7, FrameID: "frame", RendererID: "renderer", ContextID: "context"}
	huge := strings.Repeat("log line ", 1024*1024/9)
	raw := fmt.Sprintf(`{"nodes":[{"nodeId":"1","role":{"value":"RootWebArea"},"childIds":["2"]},{"nodeId":"2","parentId":"1","role":{"value":"StaticText"},"name":{"value":%q}}]}`, huge)
	read, err := ParseAccessibilityRead([]byte(raw), context, "https://example.test/log.txt", "log.txt")
	if err != nil {
		t.Fatal(err)
	}
	if len(read.Nodes) != 2 || len([]rune(read.Nodes[1].Name)) != axMaxNodeText || !read.Nodes[1].TextClipped ||
		read.ClippedTextNodes != 1 || read.Truncated || read.NodeBytes > axNodeByteBudget {
		t.Fatalf("clipped=%d nodes=%d name=%d bytes=%d truncated=%v", read.ClippedTextNodes, len(read.Nodes),
			len(read.Nodes[1].Name), read.NodeBytes, read.Truncated)
	}
	var many strings.Builder
	many.WriteString(`{"nodes":[`)
	for i := 0; i < 1500; i++ {
		if i > 0 {
			many.WriteByte(',')
		}
		fmt.Fprintf(&many, `{"nodeId":"%d","role":{"value":"StaticText"},"name":{"value":%q}}`, i+1, huge[:4000])
	}
	many.WriteString(`]}`)
	read, err = ParseAccessibilityRead([]byte(many.String()), context, "https://example.test/", "Example")
	if err != nil {
		t.Fatal(err)
	}
	if !read.Truncated || read.TruncatedBy != axTruncatedByteBudget || read.NodeBytes > axNodeByteBudget ||
		len(read.Nodes) == 0 || len(read.Nodes) >= 1500 || read.ClippedTextNodes != len(read.Nodes) {
		t.Fatalf("by=%q bytes=%d returned=%d clipped=%d", read.TruncatedBy, read.NodeBytes, len(read.Nodes), read.ClippedTextNodes)
	}
}
