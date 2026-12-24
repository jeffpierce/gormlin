package diag

import (
	"strings"
	"unicode/utf8"
)

// Redaction steps the unit event adds on top of RedactText, for the two holes
// a bounded, flattened event opens: a field whose name, not its value, says
// it is a credential, and text that was cut before the redactor saw it.

// sensitiveFieldName reports whether a unit field's key names a credential,
// by the same name policy the JSON redactor applies to object keys. Only the
// name is known here, so a token count is told by its name alone.
func sensitiveFieldName(key string) bool { return sensitiveJSONKey(key, false) && !countName(key) }

// preCut cuts s to at most limit bytes before redaction, so redaction cost
// stays bounded. It backs the cut up to the last delimiter so no partial
// token survives: a key or token sliced below its pattern's minimum length
// would no longer be recognised, and redacting a long credential earlier in
// the text can shrink it enough to pull the cut tail inside the final bound.
func preCut(s string, limit int) string {
	const mark = "…"
	if len(s) <= limit {
		return s
	}
	cut := limit - len(mark)
	if cut < 0 {
		cut = 0
	}
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	if k := strings.LastIndexAny(s[:cut], " \t\r\n,;\"'{}[]"); k >= 0 {
		cut = k + 1
	} else {
		cut = 0
	}
	return s[:cut] + mark
}

// closeOpenEncodedString handles a double-quoted string that never closes,
// which is what a cut through a JSON-encoded body leaves. The redactor stops
// scanning at such a string (redact_json.go jsonRedactions), so an escaped
// object inside it is never decoded and its \"api_token\":\"...\" pairs are
// invisible to the text patterns too. When the open string holds an escape
// it is replaced by a redacted marker; one without escapes is plain text the
// patterns already read, and is kept.
func closeOpenEncodedString(s string) string {
	for i := 0; i < len(s); {
		if s[i] != '"' {
			i++
			continue
		}
		end, closed := quotedRun(s, i)
		if !closed {
			if strings.IndexByte(s[i+1:], '\\') >= 0 {
				return s[:i] + `"` + redactedValue + `"`
			}
			return s
		}
		i = end
	}
	return s
}

func quotedRun(s string, i int) (end int, closed bool) {
	for j := i + 1; j < len(s); j++ {
		switch s[j] {
		case '\\':
			j++
		case '"':
			return j + 1, true
		}
	}
	return len(s), false
}
