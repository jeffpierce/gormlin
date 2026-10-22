package gemini

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const providerTextRunes = 320

// googleKeyPattern matches the shape of a Google API key. Google's error
// messages do not echo the key, but a provider message is untrusted text, so
// anything key-shaped is replaced before it reaches a log, a cause, or the UI.
var googleKeyPattern = regexp.MustCompile(`AIza[0-9A-Za-z_\-]{20,}`)

// longTokenPattern catches other long opaque tokens (bearer tokens, signed
// URLs) that have no diagnostic value and might be credential material.
var longTokenPattern = regexp.MustCompile(`[0-9A-Za-z_\-+/=.]{64,}`)

// sanitizeProviderText yields one bounded line of provider-authored text with
// control characters removed and credential-shaped tokens redacted. It is used
// for Google's error message and finishMessage only, never transcript text.
func sanitizeProviderText(message string) string {
	message = googleKeyPattern.ReplaceAllString(message, "[redacted-key]")
	message = longTokenPattern.ReplaceAllString(message, "[redacted]")
	var b strings.Builder
	space := false
	for _, r := range message {
		if unicode.IsSpace(r) {
			space = b.Len() > 0
			continue
		}
		if unicode.IsControl(r) || r == utf8.RuneError {
			continue
		}
		if space {
			b.WriteByte(' ')
			space = false
		}
		b.WriteRune(r)
	}
	out := b.String()
	if utf8.RuneCountInString(out) > providerTextRunes {
		out = string([]rune(out)[:providerTextRunes]) + "…"
	}
	return out
}

// enumToken accepts Google's closed enum spellings (finish reasons, block
// reasons, RPC status names, ErrorInfo reasons). Anything else is dropped so
// a malformed body cannot smuggle text through a field treated as a code.
func enumToken(value string) string {
	if value == "" || len(value) > 64 {
		return ""
	}
	for _, r := range value {
		if !(r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_') {
			return ""
		}
	}
	return value
}

// quotaToken accepts Google's quota identifiers and metric names, which are
// dotted/slashed ASCII words (for example
// "generativelanguage.googleapis.com/generate_content_free_tier_requests").
func quotaToken(value string) string {
	if value == "" || len(value) > 160 {
		return ""
	}
	for _, r := range value {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._-/", r)) {
			return ""
		}
	}
	return value
}
