package contextplan

import (
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestSummaryResultOnce(t *testing.T) {
	const text = `{"marker":9007199254740992,"foo":"<"}`
	for _, tc := range []struct {
		name, data, structured string
		count                  int
	}{
		{"identical", text, text, 1},
		{"equivalent", `{ "foo":"\u003c", "marker":9007199254740992 }`, text, 1},
		{"distinct", `{"marker":9007199254740993}`, `{"marker":2}`, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := &seam.ToolResult{Content: seam.TextContent(text), StructuredContent: []byte(tc.structured)}
			result.Content.Blocks[0].Data = []byte(tc.data)
			result.Content.Blocks = append(result.Content.Blocks, seam.ContentBlock{Type: seam.ContentBlockImage, Data: []byte(`"imagebytes"`)})
			var req seam.DispatchRequest
			req.History.Entries = []seam.TranscriptEntry{{Input: seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolResult, ToolResult: result}}}}}
			p, err := Prepare(req, nil, 1)
			if err != nil || p.SourceView != "attributed-source-v3" || strings.Count(p.Source, "marker") != tc.count || !strings.Contains(p.Source, "imagebytes") {
				t.Errorf("view=%s copies=%d want=%d err=%v", p.SourceView, strings.Count(p.Source, "marker"), tc.count, err)
			}
			for _, view := range []string{SourceViewCanonical, SourceViewHistorical, SourceViewAttributed} {
				old, err := Prepare(req, nil, 1, view)
				if err != nil || old.SourceView == p.SourceView || strings.Count(old.Source, "marker") != 3 {
					t.Errorf("%s not preserved as separate projection: %v", view, err)
				}
			}
		})
	}
}
