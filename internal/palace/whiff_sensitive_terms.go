package palace

// whiff_sensitive_terms.go — Gormlin-native. Which query terms came out of a
// credential-shaped span of the segment's own text.
//
// Recall tokenizes the query (TokenizeFieldStats, recall_field_stats.go): it
// lowercases the text and splits "sk-ant-api03-…" into its fragments plus the
// joined span. Once that has happened no redaction pattern can recognise a
// fragment as part of a key: "api03" or the key's tail is just a word. So the
// sensitive spans are found on the segment's original text, before any
// splitting, with internal/diag's own credential patterns, and every token
// those spans produce is marked. A matched term in that set is never written
// to a log; matched_terms shows it as diag's redaction marker.
//
// A segment's text is not always the prompt's: anchor extraction
// (whiff_segmentation_anchors.go) lifts a quoted span out on its own, so
// `password="…"` becomes a segment holding only the value, with its label and
// quotes gone and no credential shape left. So the run also finds the spans on
// the whole prompt once (whiffRun.sensitive), and each segment's set is that
// union its own (whiffSegmentSensitive), found on the segment's whole text even
// when recall's query is cut at seam.PalaceRecallMaxQueryBytes. Retrieval is untouched: only what is
// logged is protected.

import (
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/diag"
)

// whiffRedactedTerm is how a protected term reads in matched_terms.
const whiffRedactedTerm = "<redacted>"

// whiffSensitiveTerms returns the tokens recall would derive from the
// credential-shaped spans of query, as recall would spell them. nil means the
// query holds none.
func whiffSensitiveTerms(query string) map[string]struct{} {
	return whiffSensitiveTermsOfPrefix(query, len(query))
}

// whiffSensitiveTermsOfPrefix is whiffSensitiveTerms for the first n bytes of
// text, the query recall actually tokenizes when whiffRecallQuery cut the
// segment at seam.PalaceRecallMaxQueryBytes. The spans are found on the whole
// text, so a credential the cut leaves too short to match a pattern (an
// "sk-ant-api03-Vx" stub, a bare label) still marks every token the cut query
// yields from it. n must be on a rune boundary.
func whiffSensitiveTermsOfPrefix(text string, n int) map[string]struct{} {
	masked, count := diag.RedactTextPreservingLength(text)
	if count == 0 || len(masked) != len(text) {
		return nil
	}
	return whiffSensitiveTermsOfMasked(text[:n], masked[:n])
}

// whiffSensitiveTermsOfMasked is the tokens recall derives from query's
// credential-shaped bytes, where maskedQuery is query with those bytes masked
// (diag.RedactTextPreservingLength of a text query is a slice of). The
// masking is the source's, not query's own: a slice of the prompt keeps
// what the whole prompt showed about it.
func whiffSensitiveTermsOfMasked(query, maskedQuery string) map[string]struct{} {
	n := len(query)
	if len(maskedQuery) != n || query == maskedQuery {
		return nil
	}
	sensitive := map[string]struct{}{}
	// Every token of every masked span within the query, tokenized on its own.
	for start := 0; start < n; {
		if maskedQuery[start] == query[start] {
			start++
			continue
		}
		end := start
		for end < n && maskedQuery[end] != query[end] {
			end++
		}
		start, end = runeFloor(query, start), runeCeil(query, end)
		for _, token := range TokenizeFieldStats(query[start:end]) {
			sensitive[token] = struct{}{}
		}
		start = end
	}
	// And every token the query yields that the masked query does not: a
	// token recall forms across a span's edge is the span's too.
	clean := map[string]struct{}{}
	for _, token := range TokenizeFieldStats(maskedQuery) {
		clean[token] = struct{}{}
	}
	for _, token := range TokenizeFieldStats(query) {
		if _, ok := clean[token]; !ok {
			sensitive[token] = struct{}{}
		}
	}
	if len(sensitive) == 0 {
		return nil
	}
	return sensitive
}

// whiffSegmentSensitive is the protected-term set for one segment from its
// own text alone: the prompt's terms plus those of the query recall tokenizes
// for it, a prefix of the segment's text (whiffRecallQuery). The pipeline
// uses whiffRun.admissionSource, which also reads the prompt's masking.
func whiffSegmentSensitive(prompt map[string]struct{}, segmentText, query string) map[string]struct{} {
	return mergeWhiffTerms(prompt, whiffSensitiveTermsOfPrefix(segmentText, len(query)))
}

// protectWhiffTerms replaces each term the source protects with the
// redaction marker, and reports how many it replaced.
func protectWhiffTerms(terms []string, source whiffAdmissionSource) ([]string, int) {
	if len(source.sensitive) == 0 && !source.all {
		return terms, 0
	}
	out := make([]string, len(terms))
	protected := 0
	for i, term := range terms {
		if source.protects(strings.ToLower(term)) {
			out[i] = whiffRedactedTerm
			protected++
			continue
		}
		out[i] = term
	}
	return out, protected
}

func runeFloor(s string, i int) int {
	for i > 0 && i < len(s) && !utf8.RuneStart(s[i]) {
		i--
	}
	return i
}

func runeCeil(s string, i int) int {
	for i < len(s) && !utf8.RuneStart(s[i]) {
		i++
	}
	return i
}
