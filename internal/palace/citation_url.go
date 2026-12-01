package palace

import "strings"

// citationURLTokens answers "is this candidate inside a URL?" for both
// citation extractors (ExtractMemoryRefs and citationMatcher.extract), so the
// stored edges, drift, forward and backlinks agree. A candidate is a URL part
// when its whitespace-delimited token has "://" BEFORE it
// ("https://example.com/x/vault:1?q=1"). A "://" after the candidate is a
// neighbouring URL, not this citation: "prime:1,https://x.y/z" and markdown
// "[prime:1](https://x.y/z)" both cite prime:1. Candidates arrive in
// increasing position order, so the last token and the offset of its first
// "://" are cached and each byte of text is scanned at most twice in total.
type citationURLTokens struct {
	text       string
	start, end int
	scheme     int // absolute offset of the token's first "://", or -1
}

func (u *citationURLTokens) inURL(pos int) bool {
	if !(u.end > u.start && pos >= u.start && pos < u.end) {
		s, e := pos, pos
		for s > 0 && !citationSpaceByte(u.text[s-1]) {
			s--
		}
		for e < len(u.text) && !citationSpaceByte(u.text[e]) {
			e++
		}
		u.start, u.end, u.scheme = s, e, -1
		if i := strings.Index(u.text[s:e], "://"); i >= 0 {
			u.scheme = s + i
		}
	}
	return u.scheme >= 0 && u.scheme < pos
}

func citationSpaceByte(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\v' || b == '\f'
}
