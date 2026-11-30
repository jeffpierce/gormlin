// ported from gormlin-app internal/palace/whiff_segmentation.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: split from whiff_segmentation.go for the 300-line bound;
// this part carries exact-anchor extraction. See whiff_segmentation.go's
// header for the full split rationale and divergences; this part has none
// of its own beyond the split itself.
package palace

import (
	"regexp"
	"sort"
	"strings"
)

// ---------------------------------------------------------------------------
// Exact anchors
// ---------------------------------------------------------------------------

// whiffAnchorPattern is one exact-identifier shape. group names the
// submatch that becomes the query (0 = the whole match); the WHOLE match is
// always what gets masked out of the prose, so a quoted error string does
// not leave its quotes behind.
type whiffAnchorPattern struct {
	re    *regexp.Regexp
	group int
}

// whiffAnchorPatterns are deliberately narrow. A false positive costs a
// wasted retrieval AND deletes a span from the prose, so every pattern here
// requires structure that ordinary English does not have: a colon between a
// word and a number, an extension, an interior underscore, an embedded
// capital, a bracket pair, quotes.
//
// KNOWN GAP, stated rather than papered over: an UNQUOTED error string with
// no leading keyword — "ollama: connection refused" — is not matched,
// because the only pattern that would catch it also catches "note: see
// below" and every other prose colon. Quoted and backticked forms are
// matched, and in practice pasted errors arrive quoted or with their
// keyword attached.
var whiffAnchorPatterns = []whiffAnchorPattern{
	// Memory references: "engineering:1481", "life:2".
	{re: regexp.MustCompile(`\b[a-z][a-z0-9_-]{1,31}:[0-9]+\b`)},

	// Quoted spans — the usual shape of a pasted error string or an exact
	// phrase someone wants matched verbatim.
	{re: regexp.MustCompile(`"([^"\n]{3,200})"`), group: 1},
	{re: regexp.MustCompile("`([^`\n]{3,200})`"), group: 1},

	// Error lines with their keyword attached. The colon within a few
	// characters of the keyword is what separates "panic: runtime error:
	// ..." from the sentence "Error handling is important here."
	{re: regexp.MustCompile(`(?im)^[ \t]*(?:panic|fatal error|fatal|error|exception|traceback)[^\n]{0,8}:[^\n]{1,200}`)},

	// Ticket ids: "PROJ-1234", "#4417".
	{re: regexp.MustCompile(`\b[A-Z][A-Z0-9]{1,9}-[0-9]+\b`)},
	{re: regexp.MustCompile(`#[0-9]{1,7}\b`)},

	// File names and paths: "engine_recall.go", "internal/palace/engine.go".
	{re: regexp.MustCompile(`[\w./\\-]*\w+\.(?:go|rs|ts|tsx|js|jsx|py|java|rb|c|h|cc|cpp|cs|sql|sh|ps1|bat|toml|toon|json|ya?ml|md|txt|lua|proto)\b`)},

	// Qualified symbols: "Engine.Recall", "palace.NewNamed". The capital on
	// the right of the dot is what keeps "e.g" and "www.example" out.
	{re: regexp.MustCompile(`\b[A-Za-z_][A-Za-z0-9_]*\.[A-Z][A-Za-z0-9_]*\b`)},

	// Calls written with their parens: "WhiffAdmissionThreshold()".
	{re: regexp.MustCompile(`\b[A-Za-z_][A-Za-z0-9_]*(?:\.[A-Za-z_][A-Za-z0-9_]*)*\(\)`)},

	// SCREAMING_SNAKE constants and env vars: "BRAVE_API_KEY".
	{re: regexp.MustCompile(`\b[A-Z][A-Z0-9]*(?:_[A-Z0-9]+)+\b`)},

	// snake_case symbols: "embed_input", "time_entries".
	{re: regexp.MustCompile(`\b[a-z][a-z0-9]*(?:_[a-z0-9]+)+\b`)},
}

// anchorSpan is one accepted match: the range to mask out of the prose, and
// the text that becomes the query, which is exactly prompt[tlo:thi].
type anchorSpan struct {
	lo, hi   int
	tlo, thi int
	text     string
}

// extractWhiffAnchors lifts every exact identifier out of the prompt and
// returns them in first-appearance order alongside the prose that remains.
//
// Overlaps are resolved longest-span-wins from the left, so
// "internal/palace/engine.go" is taken whole rather than being shredded
// into the bare file name and the snake_case word inside it.
//
// Masking, not deleting: each accepted span becomes a single space, which
// keeps the surrounding sentence structure intact for the sentence
// splitter.
func extractWhiffAnchors(prompt string) (anchors []string, prose string) {
	spans, prose := extractWhiffAnchorSpans(prompt)
	for _, s := range spans {
		anchors = append(anchors, s.text)
	}
	return anchors, prose
}

// extractWhiffAnchorSpans is extractWhiffAnchors with each anchor's place in
// the prompt, so what is known about the prompt's bytes (which are part of a
// credential, whiff_sensitive_source.go) carries over to the anchor even when
// a pattern's length bound cut the anchor out of the middle of one.
func extractWhiffAnchorSpans(prompt string) (anchors []anchorSpan, prose string) {
	var spans []anchorSpan
	for _, p := range whiffAnchorPatterns {
		for _, m := range p.re.FindAllStringSubmatchIndex(prompt, -1) {
			lo, hi := m[0], m[1]
			tlo, thi := lo, hi
			if g := 2 * p.group; p.group > 0 && g+1 < len(m) && m[g] >= 0 {
				tlo, thi = m[g], m[g+1]
			}
			raw := prompt[tlo:thi]
			text := strings.TrimSpace(raw)
			if len([]rune(text)) < whiffMinAnchorRunes {
				continue
			}
			tlo += strings.Index(raw, text)
			spans = append(spans, anchorSpan{lo: lo, hi: hi, tlo: tlo, thi: tlo + len(text), text: text})
		}
	}
	if len(spans) == 0 {
		return nil, prompt
	}

	sort.Slice(spans, func(i, j int) bool {
		if spans[i].lo != spans[j].lo {
			return spans[i].lo < spans[j].lo
		}
		return spans[i].hi > spans[j].hi // longer first at the same start
	})

	var (
		masked []anchorSpan
		seen   = make(map[string]bool)
		end    int
	)
	for _, s := range spans {
		if s.lo < end {
			continue // overlaps a span already taken
		}
		end = s.hi
		if seen[s.text] {
			masked = append(masked, s) // already queried; drop the repeat
			continue
		}
		if len(anchors) >= whiffMaxAnchors {
			// Over quota. Leave it in the prose rather than losing it
			// entirely — the cap bounds retrievals, not information.
			continue
		}
		seen[s.text] = true
		anchors = append(anchors, s)
		masked = append(masked, s)
	}

	var b strings.Builder
	b.Grow(len(prompt))
	prev := 0
	for _, s := range masked {
		b.WriteString(prompt[prev:s.lo])
		b.WriteByte(' ')
		prev = s.hi
	}
	b.WriteString(prompt[prev:])
	return anchors, b.String()
}
