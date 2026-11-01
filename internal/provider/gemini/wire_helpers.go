package gemini

import (
	"encoding/json"
	"strings"
)

func rawPresent(raw json.RawMessage) bool {
	trimmed := strings.TrimSpace(string(raw))
	return trimmed != "" && trimmed != "null"
}

func boundedToken(value string, limit int) bool {
	return value != "" && len(value) <= limit && !strings.ContainsAny(value, "\x00\r\n\t")
}

func responsePartUnionInvalid(p wirePart) bool {
	if rawPresent(p.InlineData) || rawPresent(p.FileData) || rawPresent(p.ExecutableCode) || rawPresent(p.CodeExecutionResult) || rawPresent(p.VideoMetadata) {
		return true
	}
	union := 0
	for _, present := range []bool{
		p.FunctionCall != nil, p.FunctionResponse != nil,
	} {
		if present {
			union++
		}
	}
	return union > 1 || p.FunctionResponse != nil || (p.FunctionCall != nil && p.Text != "")
}
