package palace

// whiff_sensitive_source.go — Gormlin-native. Which of a segment's matched
// terms may be written to diagnostics, decided from what is known about the
// bytes they came from rather than from the segment's text alone.
//
// Three transformations lose a credential's shape before recall tokenizes it:
// the caller's prompt bound (internal/message cuts the operator's input),
// anchor extraction (a pattern's length bound, such as the error line's 200
// characters, can end inside a key), and recall's query cut
// (seam.PalaceRecallMaxQueryBytes). So sensitivity is found where the shape is
// still whole and carried through each step explicitly:
//
//   - the caller hands over the spans it found on the uncut input, or says the
//     input was too long to settle (seam.PalacePromptSensitivity);
//   - the whole prompt is masked once, and an anchor, whose place in the prompt
//     extraction records, reads its bytes' sensitivity off that masking;
//   - a segment that cannot be placed (prose, which extraction and sentence
//     splitting rebuild) also protects any term inside a sensitive token, since
//     a fragment cut from a credential is not that credential's exact token;
//   - when the caller could not settle the prompt, no term is shown.
//
// Retrieval is untouched: only what is logged is protected.

import (
	"strings"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// whiffSourceRange is where a segment's text sits in the prompt.
type whiffSourceRange struct {
	lo, hi int
	ok     bool
}

// notePromptSensitivity masks the prompt once and gathers the run's
// prompt-wide protected terms: those of its own credential spans and of the
// spans the caller handed over on ctx.
func (r *whiffRun) notePromptSensitivity(prompt string) {
	masked, _ := diag.RedactTextPreservingLength(prompt)
	if len(masked) != len(prompt) {
		masked = prompt // never: the masking preserves length
	}
	r.prompt, r.masked = prompt, masked
	r.sensitive = whiffSensitiveTermsOfMasked(prompt, masked)
	given, ok := seam.PalacePromptSensitivityFrom(r.ctx)
	if !ok {
		return
	}
	r.uncertain = given.Uncertain
	for _, span := range given.Spans {
		for _, token := range TokenizeFieldStats(span) {
			if r.sensitive == nil {
				r.sensitive = map[string]struct{}{}
			}
			r.sensitive[token] = struct{}{}
		}
	}
}

// admissionSource is the protection for decisions from segment, whose recall
// query is query (a prefix of its text, whiffRecallQuery).
func (r *whiffRun) admissionSource(segment WhiffSegment, query string) whiffAdmissionSource {
	source := whiffAdmissionSource{segment: segment.Index, all: r.uncertain}
	own := whiffSensitiveTermsOfPrefix(segment.Text, len(query))
	if lo, ok := r.placed(segment); ok && len(query) <= len(segment.Text) {
		hi := lo + len(query)
		own = mergeWhiffTerms(own, whiffSensitiveTermsOfMasked(r.prompt[lo:hi], r.masked[lo:hi]))
	} else {
		source.contained = true
	}
	source.sensitive = mergeWhiffTerms(r.sensitive, own)
	// The one-word rule is about what the PERSON asked: a prompt of one
	// meaningful word. Counting per segment let 'I like Option C.' (one
	// segment of a long prompt) admit six memories on 'option' alone.
	source.queryTerms = whiffMeaningfulTermCount(r.promptShape)
	return source
}

// whiffMeaningfulTermCount is how many distinct meaningful words text has.
func whiffMeaningfulTermCount(text string) int {
	distinct := map[string]struct{}{}
	for _, term := range TokenizeFieldStats(text) {
		if WhiffMeaningfulTerm(term) {
			distinct[term] = struct{}{}
		}
	}
	return len(distinct)
}

// placed is where segment's text starts in the run's prompt, when extraction
// recorded it and the text there is still the segment's.
func (r *whiffRun) placed(segment WhiffSegment) (int, bool) {
	src := segment.source
	if !src.ok || src.lo < 0 || src.hi > len(r.prompt) || src.lo > src.hi {
		return 0, false
	}
	return src.lo, r.prompt[src.lo:src.hi] == segment.Text
}

// protects reports whether term, lowercased, may not be logged.
func (s whiffAdmissionSource) protects(term string) bool {
	if s.all {
		return true
	}
	if _, hit := s.sensitive[term]; hit {
		return true
	}
	if !s.contained || term == "" {
		return false
	}
	for token := range s.sensitive {
		if strings.Contains(token, term) {
			return true
		}
	}
	return false
}

func mergeWhiffTerms(a, b map[string]struct{}) map[string]struct{} {
	if len(a) == 0 {
		return b
	}
	if len(b) == 0 {
		return a
	}
	merged := make(map[string]struct{}, len(a)+len(b))
	for term := range a {
		merged[term] = struct{}{}
	}
	for term := range b {
		merged[term] = struct{}{}
	}
	return merged
}
