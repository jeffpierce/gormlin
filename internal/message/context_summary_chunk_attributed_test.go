package message

import (
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestAttributedChunkRepeatsRowAndBlockAttribution(t *testing.T) {
	base := seam.DispatchRequest{}
	source := `{"prior_summary":"","removed_source_data":[{"assistant_data":[],"at":"2026-12-02T12:00:00Z","input_author":"operator","kind":"committed_entry","user_data":[{"author":"operator","text":"` + strings.Repeat("request ", 2000) + `","type":"text"}]}],"summarized_turns":[]}`
	fixed := contextplan.Estimate(contextSummaryRequest(base, contextplan.SourceViewAttributed, "", "", 512))
	offset, fragments := 0, 0
	for offset < len(source) {
		req, consumed, estimate, err := nextAttributedSummaryChunk(base, "", source, offset, fixed+200, 512)
		if err != nil {
			t.Fatal(err)
		}
		if consumed <= 0 || estimate > fixed+200 || estimate != contextplan.Estimate(req) {
			t.Fatalf("invalid fit: consumed=%d estimate=%d", consumed, estimate)
		}
		chunk := req.Command.Input.Blocks[1].Text
		if strings.Contains(chunk, "request ") {
			fragments++
			for _, want := range []string{`"at":"2026-12-02T12:00:00Z"`, `"input_author":"operator"`, `"author":"operator"`} {
				if !strings.Contains(chunk, want) {
					t.Fatalf("fragment at %d missing %s", offset, want)
				}
			}
		}
		offset += consumed
	}
	if fragments < 2 {
		t.Fatalf("block did not straddle chunks: %d", fragments)
	}
}
