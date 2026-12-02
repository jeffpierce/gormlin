package contextbrief

import (
	"regexp"
	"strings"
	"unicode"
)

// Carry reports previous items checked and those not carried into the new brief.
// Dropped identifies each item by heading and text or id.
type Carry struct {
	Checked int
	Dropped []string
}

var (
	idToken   = regexp.MustCompile(`[A-Za-z0-9][A-Za-z0-9_:./-]{6,}[A-Za-z0-9]`)
	dateLike  = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}`)
	spaces    = regexp.MustCompile(`\s+`)
	itemStart = regexp.MustCompile(`^\s*(?:[-*+]\s+|\d+[.)]\s+)`)
	itemTime  = regexp.MustCompile(`(?i)\b(?:time unknown|\d{4}-\d{2}-\d{2}(?:[T ][0-9:.]+(?:Z|[+-][0-9:]+)?)?|\d{1,2}:\d{2}(?::\d{2})?(?:\s*(?:am|pm))?)\b`)
	completed = regexp.MustCompile(`(?i)\b(?:done|obsolete)\b`)
)

// CheckCarry checks the previous brief's requests, rulings and in-flight IDs.
// It reports loss but never rejects a brief.
func CheckCarry(previous, next string) Carry {
	carry := Carry{Dropped: []string{}}
	oldSections, newSections := Sections(previous), Sections(next)
	for _, heading := range []string{"REQUESTS", "RULINGS"} {
		for _, old := range carryItems(oldSections[heading]) {
			text, when := itemText(old)
			if text == "" || strings.EqualFold(text, "none") {
				continue
			}
			carry.Checked++
			found := false
			for _, candidate := range carryItems(newSections[heading]) {
				body, time := itemText(candidate)
				if strings.Contains(normalize(body), normalize(text)) &&
					(completed.MatchString(strings.Replace(candidate, text, "", 1)) || (when != "" && time == when)) {
					found = true
					break
				}
			}
			if !found {
				carry.Dropped = append(carry.Dropped, heading+": \""+text+"\"")
			}
		}
	}
	seen := map[string]bool{}
	for _, id := range idToken.FindAllString(oldSections["IN FLIGHT"], -1) {
		if seen[id] || !strings.ContainsAny(id, "0123456789") || strings.IndexFunc(id, unicode.IsLetter) < 0 || dateLike.MatchString(id) {
			continue
		}
		seen[id] = true
		carry.Checked++
		found := hasID(newSections["IN FLIGHT"], id, false)
		if !found {
			for _, section := range newSections {
				if hasID(section, id, true) {
					found = true
					break
				}
			}
		}
		if !found {
			carry.Dropped = append(carry.Dropped, "IN FLIGHT: "+id)
		}
	}
	return carry
}

// carryItems keeps continuation lines with their list item, including multiline quotes.
func carryItems(section string) []string {
	var items []string
	for _, line := range strings.Split(section, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if itemStart.MatchString(line) || len(items) == 0 {
			items = append(items, itemStart.ReplaceAllString(line, ""))
		} else {
			items[len(items)-1] += "\n" + line
		}
	}
	return items
}

// itemText extracts a complete quoted or undelimited item and its time.
func itemText(item string) (string, string) {
	for _, pair := range [][2]string{{"\"", "\""}, {"“", "”"}} {
		if start := strings.Index(item, pair[0]); start >= 0 {
			rest := item[start+len(pair[0]):]
			if end := strings.Index(rest, pair[1]); end >= 0 {
				metadata := item[:start] + rest[end+len(pair[1]):]
				return strings.TrimSpace(rest[:end]), itemTime.FindString(metadata)
			}
		}
	}
	when := itemTime.FindString(item)
	text := itemTime.ReplaceAllString(item, "")
	return strings.Trim(strings.TrimSpace(text), " ()[]:;,-"), when
}

func hasID(section, id string, needsDone bool) bool {
	for _, item := range carryItems(section) {
		if needsDone && !completed.MatchString(item) {
			continue
		}
		for _, token := range idToken.FindAllString(item, -1) {
			if token == id {
				return true
			}
		}
	}
	return false
}

func normalize(s string) string { return spaces.ReplaceAllString(strings.TrimSpace(s), " ") }
