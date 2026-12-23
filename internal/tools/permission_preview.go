package tools

import (
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"
)

const (
	previewValueRunes = 160
	previewTotalRunes = 700
)

// secretKeyHints name argument keys whose values never reach a card.
var secretKeyHints = []string{"key", "token", "secret", "password", "passwd", "authorization", "credential", "cookie"}

// callPreview renders the call's arguments for an Ask card: short string
// values, nested values summarised, secret-looking keys hidden. It exists so
// the operator can judge the exact call; it is never logged.
func callPreview(tool string, args map[string]any) string {
	keys := make([]string, 0, len(args))
	for key := range args {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString(tool)
	for _, key := range keys {
		lower := strings.ToLower(key)
		hidden := false
		for _, hint := range secretKeyHints {
			if strings.Contains(lower, hint) {
				hidden = true
			}
		}
		value := "<hidden>"
		if !hidden {
			value = previewValue(args[key])
		}
		fmt.Fprintf(&b, " %s=%s", key, value)
	}
	return truncateRunes(b.String(), previewTotalRunes)
}

func previewValue(value any) string {
	switch v := value.(type) {
	case string:
		return fmt.Sprintf("%q", truncateRunes(v, previewValueRunes))
	case map[string]any:
		return fmt.Sprintf("{%d fields}", len(v))
	case []any:
		if names := stepNames(v); names != "" {
			return fmt.Sprintf("[%d steps: %s]", len(v), names)
		}
		return fmt.Sprintf("[%d items]", len(v))
	default:
		return truncateRunes(fmt.Sprint(v), previewValueRunes)
	}
}

func truncateRunes(value string, limit int) string {
	if utf8.RuneCountInString(value) <= limit {
		return value
	}
	runes := []rune(value)
	return string(runes[:limit]) + "..."
}

// stepNames lists what a batch would do, so the operator does not approve a
// bare count. It is empty for any other list.
func stepNames(items []any) string {
	names := make([]string, 0, len(items))
	for _, item := range items {
		step, _ := item.(map[string]any)
		name := stringValue(step, "action")
		if name == "" {
			return ""
		}
		names = append(names, truncateRunes(name, 40))
	}
	return strings.Join(names, ", ")
}
