package diag

import (
	"encoding/json"
	"strings"
)

type jsonRedaction struct {
	start, end  int
	replacement string
}

// Scan JSON fields embedded in command/error text without requiring the entire
// command to be JSON. Values are balanced before replacement; quoted keys are
// decoded so Unicode escapes cannot bypass the sensitive-name policy.
func jsonRedactions(text string, summary bool) []jsonRedaction {
	var spans []jsonRedaction
	for i := 0; i < len(text); {
		if text[i] != '"' {
			i++
			continue
		}
		end := quotedEnd(text, i)
		if end == len(text) && text[end-1] != '"' {
			break
		}
		var decoded string
		if json.Unmarshal([]byte(text[i:end]), &decoded) != nil {
			i++
			continue
		}
		next := jsonSpace(text, end)
		if next < len(text) && text[next] == ':' {
			start := jsonSpace(text, next+1)
			if sensitiveJSONKey(decoded, summary) && start < len(text) {
				finish := jsonValueEnd(text, start)
				spans = append(spans, jsonRedaction{start, finish, `"` + redactedValue + `"`})
				i = finish
				continue
			}
		} else if strings.Contains(decoded, `"`) {
			// A JSON-encoded command/body can itself contain JSON. Re-encode only
			// strings whose contents changed; retain ordinary strings byte-for-byte.
			safe, n := redactJSONText(decoded, summary)
			if n != 0 {
				encoded, _ := json.Marshal(safe)
				spans = append(spans, jsonRedaction{i, end, string(encoded)})
			}
		}
		i = end
	}
	return spans
}

func redactJSONText(text string, summary bool) (string, int) {
	spans := jsonRedactions(text, summary)
	if len(spans) == 0 {
		return text, 0
	}
	var out strings.Builder
	previous := 0
	for _, span := range spans {
		out.WriteString(text[previous:span.start])
		out.WriteString(span.replacement)
		previous = span.end
	}
	out.WriteString(text[previous:])
	return out.String(), len(spans)
}

func sensitiveJSONKey(key string, summary bool) bool {
	key = strings.ToLower(strings.NewReplacer("_", "", "-", "", " ", "").Replace(key))
	if summary {
		for _, word := range []string{"apikey", "token", "secret", "password", "credential", "cookie", "authorization", "body", "content", "transcript", "filedata", "filecontent", "base64"} {
			if strings.Contains(key, word) {
				return true
			}
		}
	}
	switch key {
	case "authorization", "proxyauthorization", "cookie", "setcookie", "password", "passwd", "credential", "credentials", "privatekey":
		return true
	}
	return strings.HasSuffix(key, "apikey") || strings.HasSuffix(key, "token") || strings.HasSuffix(key, "secret")
}

func jsonSpace(text string, i int) int {
	for i < len(text) && strings.ContainsRune(" \t\r\n", rune(text[i])) {
		i++
	}
	return i
}

// An incomplete sensitive value consumes the remaining fragment. Keeping its
// tail would disclose exactly the children this redactor promises to omit.
func quotedEnd(text string, start int) int {
	for i := start + 1; i < len(text); i++ {
		if text[i] == '\\' {
			i++
			continue
		}
		if text[i] == text[start] {
			return i + 1
		}
	}
	return len(text)
}
func jsonValueEnd(text string, start int) int {
	switch text[start] {
	case '"', '\'':
		return quotedEnd(text, start)
	case '{', '[':
		stack := []byte{text[start]}
		for i := start + 1; i < len(text); i++ {
			switch text[i] {
			case '"', '\'':
				i = quotedEnd(text, i) - 1
			case '{', '[':
				stack = append(stack, text[i])
			case '}', ']':
				expected := byte('{')
				if text[i] == ']' {
					expected = '['
				}
				if stack[len(stack)-1] != expected {
					return len(text)
				}
				stack = stack[:len(stack)-1]
				if len(stack) == 0 {
					return i + 1
				}
			}
		}
		return len(text)
	default:
		i := start
		for i < len(text) && !strings.ContainsRune(",}] \t\r\n", rune(text[i])) {
			i++
		}
		return i
	}
}
