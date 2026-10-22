// ported from gormlin-app internal/palace/whiff_segmentation_test.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: split from whiff_segmentation_test.go for the 300-line
// bound; this part carries the topic-boundary, block-coalescing and
// sentence-splitting cases. See whiff_segmentation_test.go's header for the
// full split rationale and divergences; this part has none of its own
// beyond the split itself.
package palace

import (
	"context"
	"strings"
	"testing"
)

func TestWhiffSegmenter_CutsAtTheTopicChange(t *testing.T) {
	// Three Alpha sentences then three Beta ones: one real boundary, in the
	// middle. The two half-cohesion gaps either side of it (window 2
	// straddles the change) must NOT become boundaries — that is the
	// admission guard.
	prompt := "Alpha one. Alpha two. Alpha three. Beta one. Beta two. Beta three."

	got := NewWhiffSegmenter(&blockEmbedder{}).Segment(context.Background(), prompt)

	var prose []WhiffSegment
	for _, s := range got.Segments {
		if s.Kind == WhiffSegmentProse {
			prose = append(prose, s)
		}
	}
	if len(prose) != 2 {
		t.Fatalf("prose segments = %d, want 2:\n%s", len(prose), whiffTestFormatSegments(prose))
	}
	if !strings.Contains(prose[0].Text, "Alpha") || strings.Contains(prose[0].Text, "Beta") {
		t.Errorf("first segment = %q, want the Alpha run only", prose[0].Text)
	}
	if !strings.Contains(prose[1].Text, "Beta") || strings.Contains(prose[1].Text, "Alpha") {
		t.Errorf("second segment = %q, want the Beta run only", prose[1].Text)
	}
	for i, s := range prose {
		if len(s.Vector) == 0 {
			t.Errorf("prose segment %d has no vector; the batch it came from must be reused", i)
		}
		if s.Index != i {
			t.Errorf("segment %d has Index %d", i, s.Index)
		}
	}
}

func TestCoalesceWhiffBlocks_BoundsTheBatchWithoutLosingText(t *testing.T) {
	sentences := make([]string, 250)
	for i := range sentences {
		sentences[i] = "sentence"
	}

	blocks := coalesceWhiffBlocks(sentences, whiffMaxBlocks)
	if len(blocks) != whiffMaxBlocks {
		t.Fatalf("blocks = %d, want %d — the batch budget is the cap", len(blocks), whiffMaxBlocks)
	}
	total := 0
	for _, b := range blocks {
		if b == "" {
			t.Fatal("empty block: coalescing must not drop sentences")
		}
		total += strings.Count(b, "sentence")
	}
	if total != len(sentences) {
		t.Errorf("sentences preserved = %d, want %d", total, len(sentences))
	}

	// Under the cap, sentences pass through untouched.
	if got := coalesceWhiffBlocks(sentences[:3], whiffMaxBlocks); len(got) != 3 {
		t.Errorf("blocks under the cap = %d, want 3", len(got))
	}
}

func TestSplitWhiffSentences(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want []string
	}{
		{name: "plain", in: "One. Two. Three.", want: []string{"One.", "Two.", "Three."}},
		{name: "line breaks are hard boundaries", in: "- first\n- second", want: []string{"- first", "- second"}},
		{name: "abbreviation does not split", in: "Use e.g. this one.", want: []string{"Use e.g. this one."}},
		{name: "dotted identifier does not split", in: "Call engine.Set now.", want: []string{"Call engine.Set now."}},
		{name: "blank input", in: "   \n  ", want: nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := splitWhiffSentences(tc.in)
			if len(got) != len(tc.want) {
				t.Fatalf("sentences = %q, want %q", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Errorf("sentence %d = %q, want %q", i, got[i], tc.want[i])
				}
			}
		})
	}
}

func whiffTestFormatSegments(segs []WhiffSegment) string {
	var b strings.Builder
	for _, s := range segs {
		b.WriteString("  [")
		b.WriteString(string(s.Kind))
		b.WriteString("] ")
		b.WriteString(s.Text)
		b.WriteByte('\n')
	}
	return b.String()
}
