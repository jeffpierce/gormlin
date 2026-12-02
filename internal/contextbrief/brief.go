// Package contextbrief is the one definition of the continuation brief that
// replaces a conversation's history when it compacts: its headings, the
// instructions that ask for it, and the check of what a brief actually wrote.
// The host summary (message) and the agent's own handoff (compact_controlled)
// ask for the same shape; receipts on both routes name the instruction they
// used and the headings the brief has or lacks.
package contextbrief

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Version names the brief shape and its instructions in receipts. Change it
// when the headings or either instruction change meaning.
const Version = "brief-v1"

// Headings are the brief's fixed sections, in the order they are written.
var Headings = []string{"REQUESTS", "RULINGS", "NOW", "PLAN", "IN FLIGHT", "FACTS", "CHANGES", "DEAD ENDS", "OPEN QUESTIONS", "WHERE TO LOOK"}

// Shape is what one brief wrote: the headings found and the ones not found,
// each in heading order. Both are non-nil for a checked brief.
type Shape struct {
	Present []string
	Missing []string
}

// Complete reports a brief that has every heading.
func (s Shape) Complete() bool { return len(s.Missing) == 0 }

// Digest is the hex SHA-256 of an instruction text, so a receipt names the
// exact words a model was given without repeating them.
func Digest(instruction string) string {
	sum := sha256.Sum256([]byte(instruction))
	return hex.EncodeToString(sum[:])
}

// Check reports which headings a brief writes. A heading counts when a line
// starts with it (any case; markdown marks, list bullets and numbering before
// it; '-' or '_' between its words) followed by a colon, a dash, a
// parenthetical or the end of the line, or when it appears in capitals
// followed by a colon anywhere in a line. It never rejects a brief: callers
// keep what was written and report what is missing.
func Check(text string) Shape {
	found := make(map[string]bool, len(Headings))
	for _, line := range strings.Split(text, "\n") {
		lead := trimMarks(line)
		for _, heading := range Headings {
			if found[heading] {
				continue
			}
			if rest, ok := cutHeading(lead, heading, true); ok && headingEnds(rest) {
				found[heading] = true
			} else if inlineHeading(line, heading) {
				found[heading] = true
			}
		}
	}
	shape := Shape{Present: []string{}, Missing: []string{}}
	for _, heading := range Headings {
		if found[heading] {
			shape.Present = append(shape.Present, heading)
		} else {
			shape.Missing = append(shape.Missing, heading)
		}
	}
	return shape
}

// trimMarks drops what commonly precedes a heading on its line: spaces,
// markdown heading and emphasis marks, bullets, quotes and "1." numbering.
func trimMarks(line string) string {
	s := strings.TrimSpace(line)
	for {
		before := s
		s = strings.TrimLeft(s, "#*_->•`| \t")
		digits := strings.TrimLeft(s, "0123456789")
		if digits != s && (strings.HasPrefix(digits, ".") || strings.HasPrefix(digits, ")")) {
			s = digits[1:]
		}
		if s == before {
			return s
		}
	}
}

// cutHeading matches heading at the start of s and returns what follows it.
// A space in the heading also matches '-' or '_'.
func cutHeading(s, heading string, fold bool) (string, bool) {
	if len(s) < len(heading) {
		return "", false
	}
	for i := 0; i < len(heading); i++ {
		h, c := heading[i], s[i]
		switch {
		case h == ' ':
			if c != ' ' && c != '-' && c != '_' {
				return "", false
			}
		case fold:
			if unicode.ToUpper(rune(c)) != rune(h) {
				return "", false
			}
		case c != h:
			return "", false
		}
	}
	rest := s[len(heading):]
	if r, _ := utf8.DecodeRuneInString(rest); unicode.IsLetter(r) || unicode.IsDigit(r) {
		return "", false // a longer word such as NOWHERE
	}
	return rest, true
}

// headingEnds accepts what may follow a heading at the start of a line.
func headingEnds(rest string) bool {
	rest = strings.TrimLeft(rest, "*_` \t")
	if strings.HasPrefix(rest, "(") {
		if end := strings.IndexByte(rest, ')'); end >= 0 {
			rest = strings.TrimLeft(rest[end+1:], "*_` \t")
		}
	}
	return rest == "" || strings.HasPrefix(rest, ":") || strings.HasPrefix(rest, "-") ||
		strings.HasPrefix(rest, "–") || strings.HasPrefix(rest, "—")
}

// inlineHeading finds the heading in capitals, followed by a colon, after a
// non-letter anywhere in the line ("REQUESTS: none. RULINGS: none.").
func inlineHeading(line, heading string) bool {
	for from := 0; from < len(line); {
		at := strings.Index(line[from:], heading)
		if at < 0 {
			return false
		}
		at += from
		before, _ := utf8.DecodeLastRuneInString(line[:at])
		if at == 0 || !unicode.IsLetter(before) {
			if rest, ok := cutHeading(line[at:], heading, false); ok && strings.HasPrefix(strings.TrimLeft(rest, "*_`"), ":") {
				return true
			}
		}
		from = at + len(heading)
	}
	return false
}
