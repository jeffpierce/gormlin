// ported from gormlin-app internal/palace/whiff_segmentation_test.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: split across whiff_segmentation_test.go (anchor
// extraction, dead-embedder fail-closed, never-embeds-whole-prompt cases)
// and whiff_segmentation_topics_test.go (topic-boundary, block-coalescing,
// sentence-splitting cases) for the 300-line bound. Both parts carry this
// same header.
// divergences: R47 whiff admission belongs to palace-tool-face; recall
// consumes candidates. Dropped rather than adapted: the embedGate
// concurrency-primitive tests, TestNewNamed_UsesConfiguredEmbedConcurrency
// and TestSetEmbedder_WidensASingleTextClient all exercised the quarry's
// Engine-bound embedGate/NewNamed/SetEmbedder, none of which port (Quarry
// Engine core is out of v1; see whiff_segmentation.go's port header for the
// dropped gate). TestWhiffSegmenter_BoundaryTracksAdmissionThreshold mutated
// the quarry's AutoLinkThreshold var, which this port's fixed
// WhiffAdmissionThreshold constant does not carry (R11); the boundary
// behavior it pinned is still exercised indirectly by
// TestWhiffSegmenter_CutsAtTheTopicChange against the live constant.
package palace

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// blockEmbedder returns a unit vector chosen by a marker in the text, and
// counts how it was called so a test can prove the batch path was used.
type blockEmbedder struct {
	batchCalls  int
	singleCalls int
	seen        [][]string
	err         error
}

func (b *blockEmbedder) vector(text string) []float32 {
	switch {
	case strings.Contains(text, "Alpha"):
		return []float32{1, 0}
	case strings.Contains(text, "Beta"):
		return []float32{0, 1}
	default:
		return []float32{0.6, 0.8}
	}
}

func (b *blockEmbedder) Embed(text string) ([]float32, error) {
	b.singleCalls++
	if b.err != nil {
		return nil, b.err
	}
	return b.vector(text), nil
}

func (b *blockEmbedder) EmbedBatch(_ context.Context, texts []string) ([][]float32, error) {
	b.batchCalls++
	b.seen = append(b.seen, append([]string(nil), texts...))
	if b.err != nil {
		return nil, b.err
	}
	out := make([][]float32, len(texts))
	for i, t := range texts {
		out[i] = b.vector(t)
	}
	return out, nil
}

func TestWhiffSegmenter_ExtractsExactAnchors(t *testing.T) {
	tests := []struct {
		name   string
		prompt string
		want   []string
		absent []string
	}{
		{
			name:   "db id reference",
			prompt: "the ruling is in engineering:1481 somewhere",
			want:   []string{"engineering:1481"},
		},
		{
			name:   "file path beats the bare file name inside it",
			prompt: "the seam is internal/palace/engine.go line 53",
			want:   []string{"internal/palace/engine.go"},
			absent: []string{"engine.go"},
		},
		{
			name:   "ticket and issue ids",
			prompt: "PROJ-1234 is blocked on #4417 for now",
			want:   []string{"PROJ-1234", "#4417"},
		},
		{
			name:   "error line with its keyword",
			prompt: "panic: runtime error: index out of range [5]",
			want:   []string{"panic: runtime error: index out of range [5]"},
		},
		{
			name:   "quoted error string loses its quotes",
			prompt: `it failed with "connection refused by host" again`,
			want:   []string{"connection refused by host"},
		},
		{
			name:   "symbols, calls, constants",
			prompt: "Engine.Recall must call WhiffAdmissionThreshold() and read BRAVE_API_KEY",
			want:   []string{"Engine.Recall", "WhiffAdmissionThreshold()", "BRAVE_API_KEY"},
		},
		{
			name:   "snake case symbol",
			prompt: "the embed_input helper folds the subject in",
			want:   []string{"embed_input"},
		},
		{
			name:   "ordinary prose yields nothing",
			prompt: "We should meet at 12:30 tomorrow, e.g. after the standup.",
			absent: []string{"12:30", "e.g"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			anchors, prose := extractWhiffAnchors(tc.prompt)
			for _, w := range tc.want {
				if !whiffTestContainsString(anchors, w) {
					t.Errorf("anchors = %q, want it to contain %q", anchors, w)
				}
				if strings.Contains(prose, w) {
					t.Errorf("prose %q still contains anchor %q — it must be masked out", prose, w)
				}
			}
			for _, a := range tc.absent {
				if whiffTestContainsString(anchors, a) {
					t.Errorf("anchors = %q, want it NOT to contain %q", anchors, a)
				}
			}
		})
	}
}

func TestWhiffSegmenter_AnchorsSurviveADeadEmbedderAndFailClosedOnProse(t *testing.T) {
	prompt := "engineering:1481 says the gate is bounded. The prose here should not be guessed at."

	for _, tc := range []struct {
		name string
		emb  Embedder
	}{
		{name: "no embedder", emb: nil},
		{name: "failing embedder", emb: &blockEmbedder{err: errors.New("ollama: connection refused")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := NewWhiffSegmenter(tc.emb).Segment(context.Background(), prompt)

			if !got.Degraded {
				t.Error("Degraded = false, want true when prose could not be embedded")
			}
			if got.Reason != WhiffReasonDegradedFailClosed {
				t.Errorf("Reason = %q, want %q", got.Reason, WhiffReasonDegradedFailClosed)
			}
			if got.Anchors() != 1 {
				t.Fatalf("Anchors() = %d, want 1 — anchors never needed the embedder", got.Anchors())
			}
			for _, s := range got.Segments {
				if s.Kind == WhiffSegmentProse {
					t.Errorf("prose segment %q survived a failed embed; must fail closed", s.Text)
				}
				if s.Kind == WhiffSegmentAnchor && s.Vector != nil {
					t.Errorf("anchor %q carries a vector; anchors are exact evidence", s.Text)
				}
			}
		})
	}
}

func TestWhiffSegmenter_NeverEmbedsTheWholePrompt(t *testing.T) {
	prompt := strings.Join([]string{
		"Alpha one is about the embedding gate.",
		"Alpha two is also about the embedding gate.",
		"Alpha three closes out the gate discussion.",
		"Beta one switches to the timesheet reconciliation.",
		"Beta two continues on timesheets.",
		"Beta three finishes the timesheet topic.",
	}, " ")

	emb := &blockEmbedder{}
	got := NewWhiffSegmenter(emb).Segment(context.Background(), prompt)

	if emb.batchCalls != 1 {
		t.Errorf("batchCalls = %d, want exactly 1 — one prompt is one batched call", emb.batchCalls)
	}
	if emb.singleCalls != 0 {
		t.Errorf("singleCalls = %d, want 0 — segmentation must not embed one at a time", emb.singleCalls)
	}
	if len(emb.seen) != 1 || len(emb.seen[0]) < 2 {
		t.Fatalf("embedded texts = %q, want one batch of at least 2 blocks", emb.seen)
	}
	for _, text := range emb.seen[0] {
		if strings.TrimSpace(text) == strings.TrimSpace(prompt) {
			t.Fatal("the whole prompt was embedded as one text — this is the blob the file exists to prevent")
		}
	}
	if got.Degraded {
		t.Error("Degraded = true on a healthy embedder")
	}
}

// whiffTestContainsString is a small local helper; the quarry's equivalent
// lived in engine_recent.go, which does not port.
func whiffTestContainsString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

// TestWhiffSegmenter_CutsAtTheTopicChange, TestCoalesceWhiffBlocks_..., and
// TestSplitWhiffSentences live in whiff_segmentation_topics_test.go, split
// out for the 300-line bound.
