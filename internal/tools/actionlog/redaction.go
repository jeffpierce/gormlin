package actionlog

import (
	"encoding/json"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const maxDetailBytes = 8192

type contentPreview struct {
	Type      seam.ContentBlockType `json:"type"`
	Text      string                `json:"text,omitempty"`
	MediaType string                `json:"media_type,omitempty"`
	URI       string                `json:"uri,omitempty"`
}

var (
	bearerPattern      = regexp.MustCompile(`(?i)\b(Bearer\s+)[A-Za-z0-9._~+/-]{8,}`)
	keyPattern         = regexp.MustCompile(`\b(?:sk-(?:ant-|proj-)?|AIza)[A-Za-z0-9_-]{10,}`)
	commonTokenPattern = regexp.MustCompile(`\b(?:ghp_|github_pat_|xox[baprs]-|AKIA)[A-Za-z0-9_-]{12,}`)
	assignmentPattern  = regexp.MustCompile(`(?i)\b((?:[A-Za-z_]*(?:API_KEY|TOKEN|SECRET|PASSWORD|CREDENTIAL|AUTHORIZATION|COOKIE)[A-Za-z_]*)\s*[:=]\s*)[^\s,;]+`)
)

func sensitiveKey(key string) bool {
	n := strings.ToLower(strings.ReplaceAll(strings.ReplaceAll(key, "-", "_"), " ", "_"))
	for _, piece := range []string{"api_key", "token", "secret", "password", "credential", "authorization", "cookie", "private_key", "data_base64"} {
		if strings.Contains(n, piece) {
			return true
		}
	}
	return n == "key" || n == "auth"
}

func redactText(value string) string {
	value = bearerPattern.ReplaceAllString(value, "${1}<redacted>")
	value = keyPattern.ReplaceAllString(value, "<redacted>")
	value = commonTokenPattern.ReplaceAllString(value, "<redacted>")
	value = assignmentPattern.ReplaceAllString(value, "${1}<redacted>")
	return value
}

func redactValue(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(typed))
		for key, child := range typed {
			if sensitiveKey(key) {
				out[key] = "<redacted>"
			} else {
				out[key] = redactValue(child)
			}
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for i, child := range typed {
			out[i] = redactValue(child)
		}
		return out
	case string:
		return redactText(typed)
	default:
		return typed
	}
}

func redactedArguments(raw []byte, budget int) any {
	if len(raw) == 0 {
		return "unknown (not retained)"
	}
	if len(raw) > budget {
		return "omitted (arguments exceed detail limit)"
	}
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return "unknown (malformed retained arguments)"
	}
	return redactValue(value)
}

func safePrefix(value string, max int) string {
	if len(value) <= max {
		return value
	}
	value = value[:max]
	for !utf8.ValidString(value) {
		value = value[:len(value)-1]
	}
	return value
}

func summarize(value any, budget int) string {
	var raw string
	if text, ok := value.(string); ok {
		raw = text
	} else {
		encoded, err := json.Marshal(value)
		if err != nil {
			return "unknown"
		}
		raw = string(encoded)
	}
	raw = strings.Join(strings.Fields(raw), " ")
	if len(raw) > budget {
		return safePrefix(raw, budget-1) + "…"
	}
	return raw
}

func redactedBlockText(value string, budget int) (string, bool) {
	var parsed any
	if len(value) > maxDetailBytes && json.Valid([]byte(value)) {
		return "omitted (structured result exceeds detail limit)", true
	}
	if len(value) <= maxDetailBytes && json.Unmarshal([]byte(value), &parsed) == nil {
		encoded, err := json.Marshal(redactValue(parsed))
		if err == nil {
			value = string(encoded)
		} else {
			value = redactText(value)
		}
	} else {
		value = redactText(value)
	}
	if len(value) > budget {
		return safePrefix(value, budget-1) + "…", true
	}
	return value, false
}

func redactedContent(content seam.Content, budget int) ([]contentPreview, bool) {
	out := make([]contentPreview, 0, len(content.Blocks))
	used, truncated := 0, false
	for _, block := range content.Blocks {
		if used >= budget {
			truncated = true
			break
		}
		preview := contentPreview{Type: block.Type}
		if block.Type == seam.ContentBlockImage {
			preview.MediaType = block.MediaType
			preview.URI = block.URI
		} else {
			preview.Text, truncated = redactedBlockText(block.Text, budget-used)
			used += len(preview.Text)
		}
		out = append(out, preview)
		if truncated {
			break
		}
	}
	return out, truncated
}

func summaryContent(content seam.Content) string {
	blocks, _ := redactedContent(content, 160)
	if len(blocks) == 0 {
		return "unknown (empty retained result)"
	}
	if blocks[0].Type == seam.ContentBlockImage {
		return "[image result]"
	}
	return summarize(blocks[0].Text, 160)
}
