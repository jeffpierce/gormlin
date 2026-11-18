package codex

import "unicode/utf8"

// truncateUTF8 returns at most n bytes of s, cut on a rune boundary.
func truncateUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	if n <= 0 {
		return ""
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// oneOf reports whether value is one of allowed.
func oneOf(value string, allowed ...string) bool {
	for _, candidate := range allowed {
		if value == candidate {
			return true
		}
	}
	return false
}

// unsupportedKind names an item type Gormlin does not project, keeping the
// provider's real discriminator (bounded to a safe identifier) in logs.
func unsupportedKind(raw string) string {
	clean := make([]byte, 0, len(raw))
	for i := 0; i < len(raw) && len(clean) < 48; i++ {
		c := raw[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '/' {
			clean = append(clean, c)
		}
	}
	if len(clean) == 0 {
		return "unsupported"
	}
	return "unsupported:" + string(clean)
}
