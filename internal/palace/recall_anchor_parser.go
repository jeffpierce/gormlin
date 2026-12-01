package palace

// Provenance: ported from the earlier implementation (2026-09-21).
// Recall stage 4 (exact anchor arm), owned by the recall leaf. Included alongside the leaf's named stage 3/4 files
// because recall_anchor_index.go, recall_bm25f.go, recall_fusion.go,
// recall_gate.go and recall_degraded.go all import AnchorKind/Anchor/Parse
// and cannot build without them; the per-call-rebuild rule
// applies equally to this corpus artifact.
//
// Adaptation at the type seam: none. Parse is pure string work over a text
// value; it reads no Memory, Engine, View or Store state, so it ports
// verbatim with only its package-file identity changed. Nothing was dropped.

import (
	"regexp"
	"sort"
	"strings"
)

// AnchorKind identifies a token whose exact spelling is more useful than a
// fuzzy retrieval query.
type AnchorKind string

const (
	AnchorKindDBID        AnchorKind = "db_id"
	AnchorKindTicket      AnchorKind = "ticket"
	AnchorKindPath        AnchorKind = "path"
	AnchorKindSymbol      AnchorKind = "symbol"
	AnchorKindQuotedError AnchorKind = "quoted_error"
	AnchorKindSHA         AnchorKind = "sha"
	AnchorKindVersion     AnchorKind = "version"
)

// Anchor is one exact-match token found in source text. Start and End are
// byte offsets into the original input and form a half-open interval, so
// text[Start:End] is the original span. Normalized is the lookup form:
//
//   - db IDs lower-case the database word and preserve the numeric spelling.
//   - tickets upper-case the prefix and preserve the numeric spelling.
//   - paths change '\\' to '/' but preserve case and path segments; they are
//     not cleaned, because '.' and '..' can be meaningful source text.
//   - symbols preserve case and spelling.
//   - quoted errors remove the surrounding quote characters and preserve the
//     quoted interior.
//   - SHAs and versions are lower-cased.
type Anchor struct {
	Kind       AnchorKind
	Normalized string
	Start      int
	End        int
}

var (
	anchorDBIDRE    = regexp.MustCompile(`[a-z][a-z0-9_]*:[0-9]+`)
	anchorTicketRE  = regexp.MustCompile(`[A-Z]{2,8}-[0-9]+`)
	anchorPathRE    = regexp.MustCompile(`[A-Za-z0-9._~:/\\-]+[/\\][A-Za-z0-9._~:/\\-]+`)
	anchorSymbolRE  = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*`)
	anchorSHARE     = regexp.MustCompile(`[0-9A-Fa-f]{7,64}`)
	anchorVersionRE = regexp.MustCompile(`[vV][0-9]+\.[0-9]+\.[0-9]+([-+][0-9A-Za-z.-]+)?`)
)

type anchorCandidate struct {
	kind     AnchorKind
	normal   string
	start    int
	end      int
	priority int
}

// Parse extracts deployment-neutral exact anchors from text. It performs no
// storage or retrieval work; an empty result is valid for ordinary prose.
func Parse(text string) []Anchor {
	var candidates []anchorCandidate

	for _, match := range anchorVersionRE.FindAllStringIndex(text, -1) {
		if !tokenBoundary(text, match[0], match[1]) || versionContinues(text, match[1]) {
			continue
		}
		candidates = append(candidates, anchorCandidate{
			kind: AnchorKindVersion, normal: strings.ToLower(text[match[0]:match[1]]),
			start: match[0], end: match[1], priority: 90,
		})
	}

	for _, match := range anchorPathRE.FindAllStringIndex(text, -1) {
		start, end := match[0], match[1]
		raw := strings.TrimRight(text[start:end], ".,;:!?)]}")
		end = start + len(raw)
		if raw == "" || !tokenBoundary(text, start, end) || strings.Contains(raw, "://") {
			continue
		}
		normalized := strings.ReplaceAll(raw, `\`, "/")
		if !validAnchorPath(normalized) {
			continue
		}
		candidates = append(candidates, anchorCandidate{
			kind: AnchorKindPath, normal: normalized,
			start: start, end: end, priority: 80,
		})
	}

	for _, match := range anchorDBIDRE.FindAllStringIndex(text, -1) {
		if !tokenBoundary(text, match[0], match[1]) {
			continue
		}
		candidates = append(candidates, anchorCandidate{
			kind: AnchorKindDBID, normal: text[match[0]:match[1]],
			start: match[0], end: match[1], priority: 70,
		})
	}
	for _, match := range anchorTicketRE.FindAllStringIndex(text, -1) {
		if !tokenBoundary(text, match[0], match[1]) {
			continue
		}
		candidates = append(candidates, anchorCandidate{
			kind: AnchorKindTicket, normal: text[match[0]:match[1]],
			start: match[0], end: match[1], priority: 70,
		})
	}
	for _, match := range anchorSHARE.FindAllStringIndex(text, -1) {
		if !tokenBoundary(text, match[0], match[1]) {
			continue
		}
		candidates = append(candidates, anchorCandidate{
			kind: AnchorKindSHA, normal: strings.ToLower(text[match[0]:match[1]]),
			start: match[0], end: match[1], priority: 60,
		})
	}

	for _, match := range anchorSymbolRE.FindAllStringIndex(text, -1) {
		if !tokenBoundary(text, match[0], match[1]) ||
			!isAnchorCodeSymbol(text[match[0]:match[1]]) {
			continue
		}
		candidates = append(candidates, anchorCandidate{
			kind: AnchorKindSymbol, normal: text[match[0]:match[1]],
			start: match[0], end: match[1], priority: 10,
		})
	}

	// Quoted spans have the highest priority, so anchors inside an error
	// string do not cause a second fuzzy/exact lookup for a substring.
	candidates = append(candidates, anchorQuotedCandidates(text)...)

	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].priority != candidates[j].priority {
			return candidates[i].priority > candidates[j].priority
		}
		if candidates[i].start != candidates[j].start {
			return candidates[i].start < candidates[j].start
		}
		return candidates[i].end > candidates[j].end
	})

	selected := make([]anchorCandidate, 0, len(candidates))
	for _, candidate := range candidates {
		overlaps := false
		for _, prior := range selected {
			if candidate.start < prior.end && prior.start < candidate.end {
				overlaps = true
				break
			}
		}
		if !overlaps {
			selected = append(selected, candidate)
		}
	}
	sort.SliceStable(selected, func(i, j int) bool { return selected[i].start < selected[j].start })

	if len(selected) == 0 {
		return nil
	}
	anchors := make([]Anchor, 0, len(selected))
	for _, candidate := range selected {
		anchors = append(anchors, Anchor{
			Kind: candidate.kind, Normalized: candidate.normal,
			Start: candidate.start, End: candidate.end,
		})
	}
	return anchors
}

func anchorQuotedCandidates(text string) []anchorCandidate {
	var candidates []anchorCandidate
	for i := 0; i < len(text); i++ {
		quote := text[i]
		if quote != '"' && quote != '\'' && quote != '`' {
			continue
		}
		// An apostrophe between words is punctuation, not a quote opener.
		// A valid single-quoted span is handled from its opening delimiter,
		// so skipping letter-adjacent apostrophes avoids swallowing ordinary
		// contractions and possessives.
		if quote == '\'' && i > 0 && isAnchorIdentifierByte(text[i-1]) {
			continue
		}
		for j := i + 1; j < len(text); j++ {
			if quote != '`' && text[j] == '\\' {
				j++
				continue
			}
			if text[j] != quote {
				continue
			}
			if j > i+1 && strings.TrimSpace(text[i+1:j]) != "" {
				candidates = append(candidates, anchorCandidate{
					kind: AnchorKindQuotedError, normal: text[i+1 : j],
					start: i, end: j + 1, priority: 100,
				})
			}
			i = j
			break
		}
	}
	return candidates
}

func tokenBoundary(text string, start, end int) bool {
	return (start == 0 || !isAnchorIdentifierByte(text[start-1])) &&
		(end == len(text) || !isAnchorIdentifierByte(text[end]))
}

func isAnchorIdentifierByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' ||
		b >= '0' && b <= '9' || b == '_'
}

func versionContinues(text string, end int) bool {
	return end < len(text) && (isAnchorIdentifierByte(text[end]) || text[end] == '.' ||
		text[end] == '-' || text[end] == '+')
}

func validAnchorPath(path string) bool {
	if strings.Contains(path, ":") &&
		(len(path) < 2 || path[1] != ':' || !anchorASCIILetter(path[0])) {
		return false
	}
	parts := strings.Split(path, "/")
	nonEmpty := 0
	for _, part := range parts {
		if part != "" {
			nonEmpty++
		}
	}
	return nonEmpty >= 2
}

func anchorASCIILetter(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

// isAnchorCodeSymbol reports a code-shaped identifier: snake_case, or a camel
// boundary. An acronym boundary ("HTTPServer", "IPv4", "WSLg") counts unless
// the only lowercase after it is one trailing 's': "LLMs", "PRs", "DAGs" are
// an acronym's plural, prose, and as anchors each one exact-matched every
// memory that mentions the acronym and outranked the prompt's topic (whiffs
// round 2: 12 of 25 whiff candidates for Jeff's 12:45 prompt were LLMs anchor
// hits at page ranks 1-4, gormlin_bugs:532 at 19). Lexical and dense
// retrieval still match them. Requiring two lowercase letters instead
// (c25eb8ffe) also lost IPv4, IPv6 and WSLg (w2rank_review2 R4).
func isAnchorCodeSymbol(symbol string) bool {
	if len(symbol) < 2 {
		return false
	}
	hasUnderscore := strings.Contains(symbol, "_")
	hasCamelBoundary := false
	for i := 1; i < len(symbol); i++ {
		if isAnchorLower(symbol[i-1]) && isAnchorUpper(symbol[i]) {
			hasCamelBoundary = true
		}
		if i+1 < len(symbol) && isAnchorUpper(symbol[i-1]) && isAnchorUpper(symbol[i]) && isAnchorLower(symbol[i+1]) &&
			!(symbol[i+1] == 's' && i+2 == len(symbol)) {
			hasCamelBoundary = true
		}
	}
	return hasUnderscore || hasCamelBoundary
}

func isAnchorLower(b byte) bool { return b >= 'a' && b <= 'z' }
func isAnchorUpper(b byte) bool { return b >= 'A' && b <= 'Z' }
