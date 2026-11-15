package ollama

import "strings"

// A closing tag in an argument string is data, not a protocol delimiter.
func textToolTagOutsideString(s, tag string) int {
	quoted, escaped := false, false
	for i := 0; i < len(s); i++ {
		if quoted {
			if escaped {
				escaped = false
			} else if s[i] == '\\' {
				escaped = true
			} else if s[i] == '"' {
				quoted = false
			}
		} else if s[i] == '"' {
			quoted = true
		} else if strings.HasPrefix(s[i:], tag) {
			return i
		}
	}
	return -1
}
