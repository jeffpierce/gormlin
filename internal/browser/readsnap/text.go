package readsnap

import (
	"sort"
	"unicode/utf8"
)

// textContent holds text as the Go string the page returned, with sparse
// checkpoints mapping UTF-16 code-unit offsets (the unit JS reports and the
// read_page offsets already use) to byte offsets. Memory stays ~1x the text.
type textContent struct {
	s     string
	units int
	marks []textMark
}

type textMark struct{ b, u int } // a rune boundary: byte offset, UTF-16 offset

const markStep = 1024 // UTF-16 units between checkpoints

func runeUnits(r rune) int {
	if r >= 0x10000 {
		return 2 // a surrogate pair in UTF-16; always 4 bytes in UTF-8
	}
	return 1 // includes U+FFFD, which is what a lone surrogate decodes to
}

func newTextContent(s string) *textContent {
	t := &textContent{s: s, marks: []textMark{{0, 0}}}
	u, next := 0, markStep
	for b, r := range s {
		if u >= next {
			t.marks = append(t.marks, textMark{b, u})
			next = u + markStep
		}
		u += runeUnits(r)
	}
	t.units = u
	return t
}

// locate returns the last rune boundary at or before UTF-16 offset u, and
// whether u falls inside that rune (the low half of a surrogate pair).
func (t *textContent) locate(u int) (b, bu int, mid bool) {
	if u <= 0 {
		return 0, 0, false
	}
	if u >= t.units {
		return len(t.s), t.units, false
	}
	i := sort.Search(len(t.marks), func(i int) bool { return t.marks[i].u > u }) - 1
	b, bu = t.marks[i].b, t.marks[i].u
	for b < len(t.s) {
		r, w := utf8.DecodeRuneInString(t.s[b:])
		n := runeUnits(r)
		if bu+n > u {
			return b, bu, bu < u
		}
		b += w
		bu += n
	}
	return b, bu, false
}

// textSpan is a page cut: byte and UTF-16 bounds, start inclusive.
type textSpan struct{ sb, su, eb, eu int }

func (t *textContent) text(sp textSpan) string { return t.s[sp.sb:sp.eb] }

// forward cuts the page starting at pos, at most limit units, never splitting a
// surrogate pair: a start inside a pair moves past it and an end inside a pair
// moves before it, as native_scripts_page.go does. A limit too small to hold the
// pair at the start returns the whole pair so paging always advances.
func (t *textContent) forward(pos, limit int) textSpan {
	var sp textSpan
	b, u, mid := t.locate(pos)
	if mid {
		b, u = b+4, u+2 // u is the pair's first unit; skip the whole pair
	}
	sp.sb, sp.su = b, u
	if u+limit >= t.units {
		sp.eb, sp.eu = len(t.s), t.units
		return sp
	}
	sp.eb, sp.eu, _ = t.locate(u + limit) // the boundary at or before: drops a split pair
	if sp.eu <= sp.su {
		sp.eb, sp.eu = sp.sb+4, sp.su+2
	}
	return sp
}

// backward cuts the page ending at end, at most limit units, with the same
// surrogate rule. A limit too small for the pair before end returns the pair.
func (t *textContent) backward(end, limit int) textSpan {
	var sp textSpan
	sp.eb, sp.eu, _ = t.locate(end)
	if sp.eu-limit <= 0 {
		return sp
	}
	b, u, mid := t.locate(sp.eu - limit)
	if mid {
		b, u = b+4, u+2
	}
	sp.sb, sp.su = b, u
	if sp.su >= sp.eu && sp.eu > 0 {
		sp.sb, sp.su, _ = t.locate(sp.eu - 1)
	}
	return sp
}
