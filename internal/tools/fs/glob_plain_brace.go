package fs

import (
	"path/filepath"
	"strings"
)

// While a pattern is expanded these bytes stand for a brace that is plain text
// and for the backslash that escaped it. They are not valid UTF-8, so no
// pattern from a tool call holds them.
const (
	plainOpen     = '\xff'
	plainClose    = '\xfe'
	droppedEscape = '\xfd'
)

// path.Match reads a bare brace literally, so plain text needs no escape there.
var plainBraceText = strings.NewReplacer("\xff", "{", "\xfe", "}", "\xfd", "")

// markPlainBraces marks every escaped brace and every closed group without a
// comma of its own. Braces left unmarked are alternatives or are unbalanced.
//
// On Windows a backslash before a brace may be a path separator, as in
// src\{a,b}. There it escapes only when the brace has no partner or the partner
// has a backslash too.
func markPlainBraces(pattern string) string {
	type group struct {
		at             int
		escaped, comma bool
	}
	separator := filepath.Separator == '\\'
	out := []byte(pattern)
	mark := func(at int, escaped bool) {
		if out[at] == '{' {
			out[at] = plainOpen
		} else {
			out[at] = plainClose
		}
		if escaped {
			out[at-1] = droppedEscape
		}
	}
	var open []group
	for i := 0; i < len(pattern); i++ {
		escaped := separator && i > 0 && pattern[i-1] == '\\'
		switch pattern[i] {
		case '\\':
			if !separator && i+1 < len(pattern) && strings.IndexByte(`{}\`, pattern[i+1]) >= 0 {
				i++
				if pattern[i] != '\\' {
					mark(i, true)
				}
			}
		case '{':
			open = append(open, group{at: i, escaped: escaped})
		case ',':
			if len(open) > 0 {
				open[len(open)-1].comma = true
			}
		case '}':
			if len(open) == 0 {
				if escaped {
					mark(i, true)
				}
				continue
			}
			last := open[len(open)-1]
			open = open[:len(open)-1]
			if last.escaped && escaped {
				mark(last.at, true)
				mark(i, true)
				// Escaped braces group nothing, so the comma is the outer group's.
				if last.comma && len(open) > 0 {
					open[len(open)-1].comma = true
				}
			} else if !last.comma {
				mark(last.at, false)
				mark(i, false)
			}
		}
	}
	for _, unclosed := range open {
		if unclosed.escaped {
			mark(unclosed.at, true)
		}
	}
	return string(out)
}
