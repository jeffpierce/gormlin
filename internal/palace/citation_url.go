package palace

import "strings"

// citationURLTokens answers "is this candidate inside a URL?" for both
// citation extractors (ExtractMemoryRefs and citationMatcher.extract), so the
// stored edges, drift, forward and backlinks agree. A candidate is a URL part
// when its whitespace-delimited token contains "://" anywhere, before or after
// it ("https://example.com/x/vault:1?q=1"). Candidates arrive in increasing
// position order, so the last token is cached and each byte of text is scanned
// at most twice in total.
type citationURLTokens struct {
	text       string
	start, end int
	url        bool
}

func (u *citationURLTokens) inURL(pos int) bool {
	if u.end > u.start && pos >= u.start && pos < u.end {
		return u.url
	}
	s, e := pos, pos
	for s > 0 && !citationSpaceByte(u.text[s-1]) {
		s--
	}
	for e < len(u.text) && !citationSpaceByte(u.text[e]) {
		e++
	}
	u.start, u.end = s, e
	u.url = strings.Contains(u.text[s:e], "://")
	return u.url
}

func citationSpaceByte(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\v' || b == '\f'
}
