package ollama

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const providerMessageRunes = 240

// classifyProviderMessage maps Ollama's short error reason to an adapter code.
func classifyProviderMessage(message string) string {
	lower := strings.ToLower(message)
	switch {
	case strings.Contains(lower, "does not support tools"):
		return "model_tools_unsupported"
	case strings.Contains(lower, "does not support thinking"):
		return "model_thinking_unsupported"
	case strings.Contains(lower, "requires more system memory"):
		return "model_insufficient_memory"
	// Witnessed on 0.40.4: "Multimodal data provided, but model does not
	// support multimodal requests." Older daemons: "this model is missing data
	// required for image input". Reached only when the model's facts were
	// unknown or reported vision; imageRejectionCode tells the two apart.
	case strings.Contains(lower, "does not support multimodal"), strings.Contains(lower, "required for image input"):
		return modelImageInputUnsupported
	case isContextOverflowMessage(lower):
		return contextLengthExceeded
	default:
		return "provider_rejected"
	}
}

// classifyHTTPRejection adds the HTTP status to the message classification so
// a server error, a refused key and a usage limit each get their own wording.
// A 429 is a rate limit or a usage limit only when Ollama's reason says which:
// Ollama cloud uses 429 for plan usage limits as well as request rates.
func classifyHTTPRejection(status int, message string) string {
	code := classifyProviderMessage(message)
	if code != "provider_rejected" {
		return code
	}
	lower := strings.ToLower(message)
	switch {
	case status == 429 && strings.Contains(lower, "usage limit"):
		return "usage_limit_reached"
	case status == 429 && (strings.Contains(lower, "rate limit") || strings.Contains(lower, "too many requests")):
		return "rate_limited"
	case status == 429:
		return "http_429_unqualified"
	case status == 401:
		return "provider_auth_rejected"
	case status == 403:
		return "provider_access_refused"
	case status >= 500:
		return "provider_server_error"
	}
	return code
}

// sanitizeProviderMessage yields a single line without control characters,
// at most providerMessageRunes runes.
func sanitizeProviderMessage(message string) string {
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
	if utf8.RuneCountInString(out) > providerMessageRunes {
		out = string([]rune(out)[:providerMessageRunes])
	}
	return out
}
