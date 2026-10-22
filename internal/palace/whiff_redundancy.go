// ported from gormlin-app internal/palace/whiff_redundancy.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: the quarry's package-level `l2Norm`/`cosineSimilarity`
// become `whiffL2Norm`/`whiffCosineSimilarity` (whiff_vector_math.go — see
// its header for why the name is prefixed). The `Embedder` interface this
// file depends on is declared in whiff_segmentation.go, not here, since
// that is where the quarry's own equivalent (internal/palace/engine.go)
// declared it; this file only consumes it.
// divergences: R47 whiff admission belongs to palace-tool-face; recall
// consumes candidates. The quarry's `Embedder` came from `*Engine`, which
// does not port (the seam replaces Engine with View); this file's stage
// takes an Embedder directly with no engine binding, exactly as the
// quarry's own constructor already allowed (`NewContextRedundancyStage`
// never required an Engine).
package palace

import (
	"math"
	"strings"
	"sync"
)

const (
	contextRedundancyStageName = "context_redundancy"

	// This is input chunking, not an admission floor. Keeping chunks bounded
	// lets a long turn contribute several independent semantic comparisons
	// instead of diluting the answer into one oversized embedding.
	contextRedundancyChunkWords = 256
)

// ContextRedundancyStage suppresses a memory when its content is already
// represented by the live context. It uses semantic embeddings rather than
// a substring test: differently worded context can still be redundant.
//
// A stage is normally constructed for one prompt. SetContext exists for
// callers that reuse the stage across turns; it rebuilds the context
// snapshot before the next evaluation.
type ContextRedundancyStage struct {
	mu       sync.RWMutex
	embedMu  sync.Mutex
	context  string
	embedder Embedder

	contextTexts   []string
	contextVectors [][]float32
	generation     uint64
}

// WhiffRedundancyStage is the whiff-oriented name for
// ContextRedundancyStage.
type WhiffRedundancyStage = ContextRedundancyStage

var _ WhiffStage = (*ContextRedundancyStage)(nil)

// NewContextRedundancyStage constructs a semantic redundancy gate for
// context. The embedder is optional so a missing or failed semantic signal
// never turns into an invented suppression.
func NewContextRedundancyStage(context string, embedders ...Embedder) *ContextRedundancyStage {
	stage := &ContextRedundancyStage{}
	if len(embedders) > 0 {
		stage.embedder = embedders[0]
	}
	stage.SetContext(context)
	return stage
}

// NewWhiffRedundancyStage is an equivalent constructor using the whiff
// pipeline's name.
func NewWhiffRedundancyStage(context string, embedders ...Embedder) *ContextRedundancyStage {
	return NewContextRedundancyStage(context, embedders...)
}

// Name identifies the gate in a WhiffDecision receipt.
func (s *ContextRedundancyStage) Name() string {
	return contextRedundancyStageName
}

// SetContext replaces the live context and snapshots its semantic units.
// The generation check prevents a slower embedding of an older turn from
// overwriting a newer context when a stage is reused concurrently.
func (s *ContextRedundancyStage) SetContext(context string) {
	if s == nil {
		return
	}

	s.mu.Lock()
	s.context = context
	s.contextTexts = nil
	s.contextVectors = nil
	s.generation++
	generation := s.generation
	embedder := s.embedder
	s.mu.Unlock()

	texts := contextRedundancyUnits(context)
	vectors := s.embedContext(texts, embedder)

	s.mu.Lock()
	defer s.mu.Unlock()
	if generation != s.generation {
		return
	}
	s.contextTexts = texts
	s.contextVectors = vectors
}

// Evaluate implements WhiffStage. The applied value is always read from
// the live admission calibration. A candidate passes this stage unless
// exact context-unit evidence or semantic similarity at that live floor
// proves that injecting it would repeat what the model can already see.
func (s *ContextRedundancyStage) Evaluate(c *WhiffCandidate) WhiffDecision {
	threshold := WhiffAdmissionThreshold()
	decision := WhiffDecision{
		Stage:   contextRedundancyStageName,
		Admit:   true,
		Reason:  WhiffReasonAdmittedThreshold,
		Applied: threshold,
	}
	if s == nil || c == nil {
		// There is no candidate to compare. Keep the stage fail-safe rather
		// than mislabelling malformed input as context redundancy.
		decision.Admit = false
		decision.Reason = WhiffReasonBelowThreshold
		return decision
	}

	context, texts, vectors, embedder := s.snapshot()
	candidateText := strings.TrimSpace(c.Body)
	if candidateText == "" {
		candidateText = strings.TrimSpace(c.Subject)
	}
	if candidateText == "" || strings.TrimSpace(context) == "" {
		return decision
	}

	if redundancyExactUnit(candidateText, texts) ||
		redundancySemantic(candidateText, vectors, embedder, threshold, &s.embedMu) {
		decision.Admit = false
		decision.Reason = WhiffReasonContextRedundant
		return decision
	}

	if c.ExactAnchor {
		decision.Reason = WhiffReasonAdmittedExactAnchor
	}
	return decision
}

// EvaluateWithContext is the explicit per-turn form for a reused stage.
func (s *ContextRedundancyStage) EvaluateWithContext(context string, c *WhiffCandidate) WhiffDecision {
	if s == nil {
		return (&ContextRedundancyStage{}).Evaluate(c)
	}
	s.SetContext(context)
	return s.Evaluate(c)
}

func (s *ContextRedundancyStage) snapshot() (string, []string, [][]float32, Embedder) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.context, s.contextTexts, s.contextVectors, s.embedder
}

func (s *ContextRedundancyStage) embedContext(texts []string, embedder Embedder) [][]float32 {
	if embedder == nil || len(texts) == 0 {
		return nil
	}

	s.embedMu.Lock()
	defer s.embedMu.Unlock()

	vectors := make([][]float32, 0, len(texts))
	for _, text := range texts {
		vector, err := embedder.Embed(text)
		if err != nil || !validRedundancyVector(vector) {
			continue
		}
		vectors = append(vectors, cloneRedundancyVector(vector))
	}
	if len(vectors) == 0 {
		return nil
	}
	return vectors
}

func redundancySemantic(candidate string, contextVectors [][]float32, embedder Embedder, threshold float64, embedMu *sync.Mutex) bool {
	if embedder == nil || len(contextVectors) == 0 || math.IsNaN(threshold) {
		return false
	}

	embedMu.Lock()
	candidateVector, err := embedder.Embed(candidate)
	embedMu.Unlock()
	if err != nil || !validRedundancyVector(candidateVector) {
		return false
	}

	candidateNorm := whiffL2Norm(candidateVector)
	for _, contextVector := range contextVectors {
		if len(contextVector) != len(candidateVector) {
			continue
		}
		score := whiffCosineSimilarity(candidateVector, contextVector, candidateNorm)
		if !math.IsNaN(score) && !math.IsInf(score, 0) && score >= threshold {
			return true
		}
	}
	return false
}

func redundancyExactUnit(candidate string, contextTexts []string) bool {
	want := normalizeRedundancyText(candidate)
	if want == "" {
		return false
	}
	for _, text := range contextTexts {
		if want == normalizeRedundancyText(text) {
			return true
		}
	}
	return false
}

func contextRedundancyUnits(context string) []string {
	context = strings.TrimSpace(context)
	if context == "" {
		return nil
	}

	var units []string
	seen := make(map[string]struct{})
	add := func(text string) {
		text = strings.TrimSpace(text)
		if text == "" {
			return
		}
		key := normalizeRedundancyText(text)
		if key == "" {
			return
		}
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		units = append(units, text)
	}

	add(context)
	for _, paragraph := range strings.Split(context, "\n\n") {
		add(paragraph)
	}
	for _, sentence := range strings.FieldsFunc(context, func(r rune) bool {
		return r == '.' || r == '!' || r == '?' || r == '\n'
	}) {
		add(sentence)
	}

	// A context without useful punctuation can still be much longer than an
	// embedder's comfortable input. The full context remains an evidence
	// unit; bounded chunks add recall opportunities without changing the
	// score floor.
	original := append([]string(nil), units...)
	for _, unit := range original {
		words := strings.Fields(unit)
		for start := 0; start < len(words); start += contextRedundancyChunkWords {
			end := start + contextRedundancyChunkWords
			if end > len(words) {
				end = len(words)
			}
			if end-start == len(words) {
				break
			}
			add(strings.Join(words[start:end], " "))
		}
	}
	return units
}

func normalizeRedundancyText(text string) string {
	return strings.ToLower(strings.Join(strings.Fields(text), " "))
}

func validRedundancyVector(vector []float32) bool {
	if len(vector) == 0 {
		return false
	}
	for _, value := range vector {
		if math.IsNaN(float64(value)) || math.IsInf(float64(value), 0) {
			return false
		}
	}
	return whiffL2Norm(vector) != 0
}

func cloneRedundancyVector(vector []float32) []float32 {
	copyOfVector := make([]float32, len(vector))
	copy(copyOfVector, vector)
	return copyOfVector
}
