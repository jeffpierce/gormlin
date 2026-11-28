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
// union its own (whiffSegmentSensitive). Retrieval is untouched: only what is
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
	masked, count := diag.RedactTextPreservingLength(query)
	if count == 0 || len(masked) != len(query) {
		return nil
	}
	sensitive := map[string]struct{}{}
	// Every token of every masked span, tokenized on its own.
	for start := 0; start < len(query); {
		if masked[start] == query[start] {
			start++
			continue
		}
		end := start
		for end < len(query) && masked[end] != query[end] {
			end++
		}
		start, end = runeFloor(query, start), runeCeil(query, end)
		for _, token := range TokenizeFieldStats(query[start:end]) {
			sensitive[token] = struct{}{}
		}
		start = end
	}
	// And every token the full text yields that the masked text does not: a
	// token recall forms across a span's edge is the span's too.
	clean := map[string]struct{}{}
	for _, token := range TokenizeFieldStats(masked) {
		clean[token] = struct{}{}
	}
	for _, token := range TokenizeFieldStats(query) {
		if _, ok := clean[token]; !ok {
			sensitive[token] = struct{}{}
		}
	}
	return sensitive
}

// whiffSegmentSensitive is the protected-term set for one segment: the terms
// from the whole prompt's credential spans plus those of the segment's own
// query text.
func whiffSegmentSensitive(prompt map[string]struct{}, query string) map[string]struct{} {
	own := whiffSensitiveTerms(query)
	if len(prompt) == 0 {
		return own
	}
	if len(own) == 0 {
		return prompt
	}
	merged := make(map[string]struct{}, len(prompt)+len(own))
	for term := range prompt {
		merged[term] = struct{}{}
	}
	for term := range own {
		merged[term] = struct{}{}
	}
	return merged
}

// protectWhiffTerms replaces each term in sensitive with the redaction
// marker, and reports how many it replaced.
func protectWhiffTerms(terms []string, sensitive map[string]struct{}) ([]string, int) {
	if len(sensitive) == 0 {
		return terms, 0
	}
	out := make([]string, len(terms))
	protected := 0
	for i, term := range terms {
		if _, hit := sensitive[strings.ToLower(term)]; hit {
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
