// Package contextbrief is the one definition of the continuation brief that
// replaces a conversation's history when it compacts: its headings, the
// instructions that ask for it, and the checks of what a brief actually wrote
// (its headings, and what a rolling brief carried forward from the previous
// one). The host summary (message) and the agent's own handoff
// (compact_controlled, contextcontrol) use this package; neither keeps a copy.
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

// Shape is what one brief wrote, each list in heading order and non-nil for
// a checked brief: headings that start a line, headings never written, and
// written headings with nothing under them (not even "none").
type Shape struct {
	Present []string
	Missing []string
	Empty   []string
}

// Complete reports a brief that writes every heading with something under it.
func (s Shape) Complete() bool { return len(s.Missing) == 0 && len(s.Empty) == 0 }

// Digest is the hex SHA-256 of an instruction text, so a receipt names the
// exact words a model was given without repeating them.
func Digest(instruction string) string {
	sum := sha256.Sum256([]byte(instruction))
	return hex.EncodeToString(sum[:])
}

// Check reports which headings a brief writes. It never rejects a brief:
// callers keep what was written and report what is missing or empty.
func Check(text string) Shape {
	sections := Sections(text)
	shape := Shape{Present: []string{}, Missing: []string{}, Empty: []string{}}
	for _, heading := range Headings {
		body, ok := sections[heading]
		switch {
		case !ok:
			shape.Missing = append(shape.Missing, heading)
		case strings.TrimSpace(body) == "":
			shape.Present = append(shape.Present, heading)
			shape.Empty = append(shape.Empty, heading)
		default:
			shape.Present = append(shape.Present, heading)
		}
	}
	return shape
}

// Sections splits a brief at its heading lines. A heading counts only at the
// start of a line (after markdown marks, bullets or "1." numbering), in any
// case, followed by a colon, a parenthetical, or the end of the line; in
// capitals a dash may follow too. A heading named inside a sentence or a
// quote is body text. A body runs to the next heading line; a heading line
// repeating one already seen is body text of the section it sits in.
func Sections(text string) map[string]string {
	out := map[string]string{}
	current := ""
	var body strings.Builder
	flush := func() {
		if current != "" {
			out[current] = strings.TrimSpace(body.String())
		}
		body.Reset()
	}
	for _, line := range strings.Split(text, "\n") {
		if heading, rest, ok := headingLine(line); ok && !hasKey(out, heading) && heading != current {
			flush()
			current = heading
			body.WriteString(rest)
			continue
		}
		if current != "" {
			body.WriteString("\n" + line)
		}
	}
	flush()
	return out
}

func hasKey(m map[string]string, key string) bool {
	_, ok := m[key]
	return ok
}

// Lead is the first line of a heading's body with its marks trimmed, or "".
func Lead(text, heading string) string {
	for _, line := range strings.Split(Sections(text)[heading], "\n") {
		if line = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "#*_->`| \t")); line != "" {
			return line
		}
	}
	return ""
}

func headingLine(line string) (string, string, bool) {
	lead := trimMarks(line)
	for _, heading := range Headings {
		rest, ok := cutHeading(lead, heading)
		if !ok {
			continue
		}
		upper := strings.HasPrefix(lead, heading) || strings.HasPrefix(lead, strings.ReplaceAll(heading, " ", "_")) ||
			strings.HasPrefix(lead, strings.ReplaceAll(heading, " ", "-"))
		if body, ends := headingEnds(rest, upper); ends {
			return heading, body, true
		}
	}
	return "", "", false
}

// trimMarks drops what commonly precedes a heading on its line: spaces,
// markdown heading and emphasis marks, bullets, quote marks and numbering.
func trimMarks(line string) string {
	s := strings.TrimSpace(line)
	for {
		before := s
		s = strings.TrimLeft(s, "#*_->`| \t")
		digits := strings.TrimLeft(s, "0123456789")
		if digits != s && (strings.HasPrefix(digits, ".") || strings.HasPrefix(digits, ")")) {
			s = digits[1:]
		}
		if s == before {
			return s
		}
	}
}

// cutHeading matches heading at the start of s in any case and returns what
// follows it. A space in the heading also matches '-' or '_'.
func cutHeading(s, heading string) (string, bool) {
	if len(s) < len(heading) {
		return "", false
	}
	for i := 0; i < len(heading); i++ {
		h, c := heading[i], s[i]
		if h == ' ' {
			if c != ' ' && c != '-' && c != '_' {
				return "", false
			}
		} else if unicode.ToUpper(rune(c)) != rune(h) {
			return "", false
		}
	}
	rest := s[len(heading):]
	if r, _ := utf8.DecodeRuneInString(rest); unicode.IsLetter(r) || unicode.IsDigit(r) {
		return "", false // a longer word such as NOWHERE
	}
	return rest, true
}

// headingEnds accepts what may follow a heading and returns the body text on
// the heading's own line.
func headingEnds(rest string, upper bool) (string, bool) {
	rest = strings.TrimLeft(rest, "*_` \t")
	if strings.HasPrefix(rest, "(") {
		if end := strings.IndexByte(rest, ')'); end >= 0 {
			rest = strings.TrimLeft(rest[end+1:], "*_` \t")
		}
	}
	switch {
	case rest == "":
		return "", true
	case strings.HasPrefix(rest, ":"):
		return strings.TrimSpace(strings.TrimLeft(rest[1:], "*_`")), true
	case upper && (strings.HasPrefix(rest, "-") || strings.HasPrefix(rest, "\u2013") || strings.HasPrefix(rest, "\u2014")):
		_, size := utf8.DecodeRuneInString(rest)
		return strings.TrimSpace(rest[size:]), true
	}
	return "", false
}
