package webmcp

import (
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

// units counts s in UTF-16 code units, the unit every wire bound is written in.
func units(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

// hasControl reports a control character anywhere in s.
func hasControl(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

// clipUnits cuts s to at most max UTF-16 units on a rune boundary and says
// whether it cut anything.
func clipUnits(s string, max int) (string, bool) {
	n := 0
	for i, r := range s {
		w := utf16.RuneLen(r)
		if n+w > max {
			return s[:i], true
		}
		n += w
	}
	return s, false
}

// clipBytes cuts s to at most max bytes on a rune boundary.
func clipBytes(s string, max int) (string, bool) {
	if len(s) <= max {
		return s, false
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut], true
}

// cleanName removes control characters from a page- or input-authored name and
// clips it to max units, for causes, audit lines and logs.
func cleanName(s string, max int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == utf8.RuneError {
			return -1
		}
		return r
	}, s)
	out, _ := clipUnits(s, max)
	return out
}
