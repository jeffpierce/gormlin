package contextbrief

import (
	"regexp"
	"strings"
	"unicode"
)

// Carry is what a rolling brief kept of the previous one. Checked counts the
// previous brief's items: each quote under REQUESTS and RULINGS and each id
// under IN FLIGHT. Dropped lists those the new brief no longer mentions at
// all, as "HEADING: item". An item marked done or obsolete still names its
// quote's opening words or its id, so it is not dropped.
type Carry struct {
	Checked int
	Dropped []string
}

var (
	quotedSpan = regexp.MustCompile("\"([^\"\\n]{8,})\"|\u201c([^\u201d\\n]{8,})\u201d")
	idToken    = regexp.MustCompile(`[A-Za-z0-9][A-Za-z0-9_:./-]{6,}[A-Za-z0-9]`)
	dateLike   = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}`)
	spaces     = regexp.MustCompile(`\s+`)
)

// openingWords is how much of a quote must survive for it to count as carried
// when the new brief shortens a fulfilled request to its result line.
const openingWords = 40

// CheckCarry compares a new rolling brief with the previous one. A previous
// text without brief headings (an older summary) has no items to check.
func CheckCarry(previous, next string) Carry {
	carry := Carry{Dropped: []string{}}
	sections := Sections(previous)
	haystack := normalize(next)
	for _, heading := range []string{"REQUESTS", "RULINGS"} {
		for _, match := range quotedSpan.FindAllStringSubmatch(sections[heading], -1) {
			quote := normalize(match[1] + match[2])
			carry.Checked++
			if !strings.Contains(haystack, quote) && !strings.Contains(haystack, prefix(quote, openingWords)) {
				carry.Dropped = append(carry.Dropped, heading+": \""+match[1]+match[2]+"\"")
			}
		}
	}
	seen := map[string]bool{}
	for _, id := range idToken.FindAllString(sections["IN FLIGHT"], -1) {
		if seen[id] || !strings.ContainsAny(id, "0123456789") || strings.IndexFunc(id, unicode.IsLetter) < 0 || dateLike.MatchString(id) {
			continue
		}
		seen[id] = true
		carry.Checked++
		if !strings.Contains(next, id) {
			carry.Dropped = append(carry.Dropped, "IN FLIGHT: "+id)
		}
	}
	return carry
}

func normalize(s string) string { return spaces.ReplaceAllString(strings.TrimSpace(s), " ") }

func prefix(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && (s[n]&0xC0) == 0x80 {
		n--
	}
	return s[:n]
}
