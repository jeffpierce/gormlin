package introspect

import (
	"bytes"
	"regexp"
	"regexp/syntax"
	"strings"
)

// compileLogFilter builds the line matcher for a search filter. The filter is
// a case-insensitive regular expression, but operation IDs and plain words
// are by far the common case and Go's (?i) regexp reads about a tenth as fast
// as a byte search, so an ASCII filter with no regular-expression syntax is
// matched as a plain case-insensitive substring. Everything else goes through
// the regexp engine, behind a substring pre-check on the longest literal the
// expression requires (diag.log.rotated, op-[0-9]+, ...) when it has one.
func compileLogFilter(filter string) (lineMatcher, error) {
	if filter != "" && regexp.QuoteMeta(filter) == filter && isASCII(filter) {
		return newFoldLiteral(filter), nil
	}
	re, err := regexp.Compile("(?i)" + filter)
	if err != nil {
		return nil, err
	}
	if literal := requiredLiteral(filter); len(literal) >= 3 {
		return guardedRegexp{literal: newFoldLiteral(literal), re: re}, nil
	}
	return re, nil
}

type guardedRegexp struct {
	literal foldLiteral
	re      *regexp.Regexp
}

func (g guardedRegexp) Match(line []byte) bool { return g.literal.Match(line) && g.re.Match(line) }

// requiredLiteral returns the longest ASCII literal that every match of the
// expression must contain, or "". Only top-level literal pieces of a
// concatenation count, so alternations and optional parts never contribute.
func requiredLiteral(filter string) string {
	parsed, err := syntax.Parse("(?i)"+filter, syntax.Perl)
	if err != nil {
		return ""
	}
	pieces := []*syntax.Regexp{parsed}
	if parsed.Op == syntax.OpConcat {
		pieces = parsed.Sub
	}
	best := ""
	for _, piece := range pieces {
		if piece.Op == syntax.OpLiteral {
			if text := string(piece.Rune); isASCII(text) && len(text) > len(best) {
				best = text
			}
		}
	}
	return strings.ToLower(best)
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

type foldLiteral struct{ lower, upper []byte }

func newFoldLiteral(s string) foldLiteral {
	m := foldLiteral{lower: bytes.ToLower([]byte(s)), upper: bytes.ToUpper([]byte(s))}
	return m
}

func (m foldLiteral) Match(line []byte) bool {
	n := len(m.lower)
	for start := 0; start+n <= len(line); {
		// Candidates are positions holding the first byte in either case.
		window := line[start : len(line)-n+1]
		at := bytes.IndexByte(window, m.lower[0])
		if m.upper[0] != m.lower[0] {
			bound := window
			if at >= 0 {
				bound = window[:at]
			}
			if other := bytes.IndexByte(bound, m.upper[0]); other >= 0 {
				at = other
			}
		}
		if at < 0 {
			return false
		}
		pos := start + at
		if m.equalFoldAt(line[pos : pos+n]) {
			return true
		}
		start = pos + 1
	}
	return false
}

func (m foldLiteral) equalFoldAt(candidate []byte) bool {
	for i, c := range candidate {
		if c != m.lower[i] && c != m.upper[i] {
			return false
		}
	}
	return true
}
