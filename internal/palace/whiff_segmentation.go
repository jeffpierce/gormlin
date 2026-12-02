// ported from the earlier implementation's whiff_segmentation.go
// ported 2026-09-21
// seam adaptation: split across whiff_segmentation.go (types, WhiffSegmenter,
// Segment), whiff_segmentation_anchors.go (exact-anchor extraction) and
// whiff_segmentation_topics.go (sentence splitting, block coalescing,
// TextTiling) for the 300-line bound — the earlier file is 623 lines. All
// three parts carry this same header; the split is by named stage, matching
// the file's own existing `// ---` section dividers. The earlier
// `Embedder` interface (declared beside its Engine, which does not port —
// that Engine core is out of v1) is declared fresh here,
// scoped to this leaf, since nothing else in this worktree declares it yet.
// The earlier `Engine.WhiffSegmenter()` convenience constructor and its
// `embedGate` concurrency primitive are dropped: there is no Engine to bind
// to in the seam, and no caller in this worktree wires a concrete Embedder
// yet (see the divergence note below). `l2Norm`/`cosineSimilarity` become
// `whiffL2Norm`/`whiffCosineSimilarity` (whiff_vector_math.go).
// divergences: whiff admission belongs to the tool face; recall
// consumes candidates. The per-engine embed concurrency gate
// (`Engine.embedGate`) is not ported: Gormlin's embedding concurrency is bounded
// at the Store level (`Store.embeddingGate`, embedding_http.go) for
// `Store.generateEmbedding`, which is a single-input call with no batch
// primitive — a genuine capability gap against this file's "one batched
// call" design, not a type-seam-only adaptation. No concrete Embedder is
// wired to a live caller in this port; blocked/requests records the two
// follow-ups this leaves open: (1) a caller must supply a concrete Embedder
// (single or batched) once one exists, and (2) if that Embedder is
// Store-backed, its own concurrency bound replaces the dropped gate.
package palace

import (
	"context"
	"log/slog"
	"strings"
)

// Embedder is the minimal text-embedding capability whiff_segmentation.go
// and whiff_redundancy.go need. It is declared here, scoped to this leaf,
// because the earlier declaration lives on that implementation's Engine
// core, which is out of v1 (see this file's port header).
// A concrete implementation may embed one text at a time and loop for
// EmbedBatch, or issue a genuine batched call; nothing here requires
// either shape specifically.
type Embedder interface {
	// Embed returns one text's embedding vector.
	Embed(text string) ([]float32, error)
	// EmbedBatch returns each text's embedding vector, in the same order as
	// texts. Implementations that have no batch primitive of their own may
	// loop over Embed; segmentation still only ever issues one EmbedBatch
	// call per prompt, so a looping implementation costs at most
	// whiffMaxBlocks calls rather than one, which is the concrete
	// consequence of the capability gap this file's port header names.
	EmbedBatch(ctx context.Context, texts []string) ([][]float32, error)
}

// WhiffSegmentKind distinguishes the two retrieval paths a segment feeds.
type WhiffSegmentKind string

const (
	// WhiffSegmentAnchor is an exact identifier lifted verbatim out of the
	// prompt. Length-independent, position-independent, unsegmented, and
	// qualifying on its own — a candidate reached through one of these is
	// what WhiffCandidate.ExactAnchor records.
	WhiffSegmentAnchor WhiffSegmentKind = "anchor"

	// WhiffSegmentProse is one topic-coherent run of the remaining text.
	WhiffSegmentProse WhiffSegmentKind = "prose"
)

// WhiffSegment is one retrieval query derived from the prompt.
type WhiffSegment struct {
	// Index is the segment's position in the segmentation, and is what a
	// WhiffCandidate.SegmentIndex refers to.
	Index int

	Kind WhiffSegmentKind
	Text string

	// Vector is the segment's embedding: the mean of its blocks' vectors
	// for prose, nil for an anchor. Carried so the retrieval stage reuses
	// the batch this file already paid for instead of embedding the same
	// text a second time. An anchor has no vector because it is exact
	// evidence, not semantic evidence.
	Vector []float32

	// source is where an anchor's Text sits in the prompt; prose has none
	// (whiff_sensitive_source.go).
	source whiffSourceRange
}

// WhiffSegmentation is one prompt's worth of segments plus why anything is
// missing. Zero segments is a normal, frequent, correct outcome.
type WhiffSegmentation struct {
	Segments []WhiffSegment

	// Degraded reports that prose segmentation did not run — no embedder,
	// or the embed call failed. Anchors are unaffected.
	Degraded bool

	// Reason is set only when Degraded, and is always
	// WhiffReasonDegradedFailClosed. Present so the observation can carry
	// the suppression reason without the caller inventing one.
	Reason WhiffReason

	// Kept within Palace so the owner can log the typed embedding cause
	// without exposing it in the prompt observation.
	embeddingErr error
}

// Anchors reports how many segments are exact anchors. Cheap; used by
// callers that want to know the prompt carried exact evidence without
// walking Segments.
func (s WhiffSegmentation) Anchors() int {
	n := 0
	for i := range s.Segments {
		if s.Segments[i].Kind == WhiffSegmentAnchor {
			n++
		}
	}
	return n
}

// Structural bounds. None of these is a relevance threshold — they bound
// how much work one prompt may cost, which is a different question from
// what counts as relevant (see WhiffAdmissionThreshold for that, and note
// it is a function call, not a number).
const (
	// whiffMaxBlocks caps how many blocks one prompt is embedded as, so
	// segmentation is bounded regardless of an implementation's batching
	// shape (see the Embedder doc comment for the capability-gap caveat).
	whiffMaxBlocks = 60

	// whiffWindowBlocks is the TextTiling window: how many blocks on each
	// side of a gap are averaged before the two sides are compared. One
	// block per side is noisy — a single short sentence can look unrelated
	// to its own paragraph — and a wide window smears real boundaries. Two
	// is Hearst's small-block setting and it behaves.
	whiffWindowBlocks = 2

	// whiffMaxAnchors caps how many exact anchors one prompt may
	// contribute. A pasted stack trace can carry hundreds of file names;
	// each is a separate retrieval, and past a dozen they are all the same
	// incident. Anchors beyond the cap are left in the prose rather than
	// dropped.
	whiffMaxAnchors = 12

	// whiffMinAnchorRunes rejects anchors too short to identify anything.
	whiffMinAnchorRunes = 3
)

// WhiffSegmenter segments prompts. Safe for concurrent use: it holds no
// per-prompt state.
type WhiffSegmenter struct {
	// embedder is the caller-supplied embedder. nil is legal and means
	// every prompt degrades to anchors only.
	embedder Embedder

	// MaxBlocks and Window override the structural bounds above. Zero means
	// the default; set them before the first Segment call.
	MaxBlocks int
	Window    int
}

// NewWhiffSegmenter builds a segmenter over an embedder. A nil embedder is
// legal and yields anchors only, marked degraded — the correct fail-closed
// result when no caller has wired a concrete Embedder yet (see this file's
// port header).
func NewWhiffSegmenter(emb Embedder) *WhiffSegmenter {
	return &WhiffSegmenter{embedder: emb}
}

func (s *WhiffSegmenter) maxBlocks() int {
	if s.MaxBlocks > 0 {
		return s.MaxBlocks
	}
	return whiffMaxBlocks
}

func (s *WhiffSegmenter) window() int {
	if s.Window > 0 {
		return s.Window
	}
	return whiffWindowBlocks
}

// Segment turns one prompt into retrieval segments: anchors first, in the
// order they appear, then prose topics in reading order.
//
// Anchors come first deliberately. They are the evidence that survives a
// dead embedder, so a caller truncating the list keeps the strongest
// queries.
func (s *WhiffSegmenter) Segment(ctx context.Context, prompt string) WhiffSegmentation {
	var out WhiffSegmentation
	if strings.TrimSpace(prompt) == "" {
		return out
	}

	anchors, prose := extractWhiffAnchorSpans(prompt)
	for _, a := range anchors {
		out.Segments = append(out.Segments, WhiffSegment{
			Index:  len(out.Segments),
			Kind:   WhiffSegmentAnchor,
			Text:   a.text,
			source: whiffSourceRange{lo: a.tlo, hi: a.thi, ok: true},
		})
	}

	blocks := coalesceWhiffBlocks(splitWhiffSentences(prose), s.maxBlocks())
	if len(blocks) == 0 {
		return out // anchors only; nothing left to segment, not a degradation
	}
	if s.embedder == nil {
		out.Degraded = true
		out.Reason = WhiffReasonDegradedFailClosed
		return out
	}

	vecs, err := s.embedder.EmbedBatch(ctx, blocks)
	if err != nil || len(vecs) != len(blocks) {
		// Debug, not Warn: a whiff runs on EVERY prompt — warning here would
		// drown the log for a feature whose silence is a correct outcome.
		slog.Debug("palace: whiff prose segmentation skipped — embed unavailable",
			"module", "palace", "blocks", len(blocks), "err", err)
		out.embeddingErr = err
		out.Degraded = true
		out.Reason = WhiffReasonDegradedFailClosed
		return out
	}
	for i, v := range vecs {
		if len(v) == 0 || len(v) != len(vecs[0]) {
			slog.Debug("palace: whiff prose segmentation skipped — ragged vectors",
				"module", "palace", "block", i, "dims", len(v), "want_dims", len(vecs[0]))
			out.Degraded = true
			out.Reason = WhiffReasonDegradedFailClosed
			return out
		}
	}

	for _, r := range whiffTopicRanges(vecs, s.window()) {
		out.Segments = append(out.Segments, WhiffSegment{
			Index:  len(out.Segments),
			Kind:   WhiffSegmentProse,
			Text:   strings.Join(blocks[r.lo:r.hi], " "),
			Vector: meanVector(vecs[r.lo:r.hi]),
		})
	}
	return out
}

// Exact-anchor extraction (extractWhiffAnchors and its helpers) lives in
// whiff_segmentation_anchors.go; sentence splitting, block coalescing and
// TextTiling (whiffTopicRanges and meanVector) live in
// whiff_segmentation_topics.go. Both are split out for the 300-line bound
// (see this file's port header).
