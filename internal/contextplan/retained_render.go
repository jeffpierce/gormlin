package contextplan

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
)

// inlineSpanLimit is the longest span shown inline: ⟦R94: 7⟧. A longer span,
// one with a line break, or one holding a bracket is named only: ⟦R94⟧.
const inlineSpanLimit = 80

// placeholderReach bounds how far back a chunk cut looks for an open ⟦.
const placeholderReach = inlineSpanLimit + 48

func renderPlaceholder(id int, text string) string {
	if len(text) > inlineSpanLimit || strings.ContainsAny(text, "\r\n") ||
		strings.Contains(text, placeholderOpen) || strings.Contains(text, placeholderClose) {
		return retainedPlaceholder(id)
	}
	return fmt.Sprintf("%sR%d: %s%s", placeholderOpen, id, text, placeholderClose)
}

// renderNarrative rewrites each placeholder the summarizer wrote, bare or with
// a value, to the host's rendering of that span, so an inline value is always
// the retained text. Ids it does not hold are left as written. Idempotent.
func renderNarrative(narrative string, retained []RetainedSourceExcerpt) string {
	texts := make(map[int]string, len(retained))
	for _, item := range retained {
		texts[item.ID] = item.Text
	}
	var b strings.Builder
	for rest := narrative; ; {
		open := strings.Index(rest, placeholderOpen+"R")
		if open < 0 {
			b.WriteString(rest)
			return b.String()
		}
		b.WriteString(rest[:open])
		rest = rest[open:]
		id, end := parsePlaceholder(rest)
		if text, ok := texts[id]; ok && end > 0 {
			b.WriteString(renderPlaceholder(id, text))
			rest = rest[end:]
			continue
		}
		b.WriteString(placeholderOpen)
		rest = rest[len(placeholderOpen):]
	}
}

// parsePlaceholder reads ⟦R<id>⟧ or ⟦R<id>: value⟧ at the start of s and
// returns the id and the byte length, or 0, 0.
func parsePlaceholder(s string) (int, int) {
	i := len(placeholderOpen) + 1
	j := digitRun(s, i)
	if j == i || s[i] == '0' || j-i > 9 {
		return 0, 0
	}
	id := 0
	for _, c := range s[i:j] {
		id = id*10 + int(c-'0')
	}
	if strings.HasPrefix(s[j:], placeholderClose) {
		return id, j + len(placeholderClose)
	}
	if !strings.HasPrefix(s[j:], ": ") {
		return 0, 0
	}
	close := strings.Index(s[j:], placeholderClose)
	if close < 0 || strings.Contains(s[j:j+close], "\n") {
		return 0, 0
	}
	return id, j + close + len(placeholderClose)
}

// PlaceholderSafeCut moves a cut that would split a ⟦…⟧ placeholder back to
// the placeholder's start. A stray ⟦ with no ⟧ nearby is not one.
func PlaceholderSafeCut(source string, cut int) int {
	from := max(0, cut-placeholderReach)
	open := strings.LastIndex(source[from:cut], placeholderOpen)
	if open < 0 {
		return cut
	}
	open += from
	if strings.Contains(source[open:cut], placeholderClose) ||
		!strings.Contains(source[cut:min(len(source), cut+placeholderReach)], placeholderClose) {
		return cut
	}
	return open
}

// RetainedSummaryRefs counts the spans a sealed summary carries and their
// first and last ids, without decoding it: each span's wire starts "ref".
func RetainedSummaryRefs(summary string) (count, first, last int) {
	marker := `"ref":"` + placeholderOpen + "R"
	count = strings.Count(summary, marker)
	if count == 0 {
		return 0, 0, 0
	}
	first, _ = parsePlaceholder(summary[strings.Index(summary, marker)+len(`"ref":"`):])
	last, _ = parsePlaceholder(summary[strings.LastIndex(summary, marker)+len(`"ref":"`):])
	return count, first, last
}

// sameJSON reports whether raw and the text string hold equal JSON values.
func sameJSON(raw json.RawMessage, text string) bool {
	var a, b any
	return json.Unmarshal(raw, &a) == nil && json.Unmarshal([]byte(text), &b) == nil && reflect.DeepEqual(a, b)
}
