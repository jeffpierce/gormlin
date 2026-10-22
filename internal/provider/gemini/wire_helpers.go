package gemini

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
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

func canonicalResultText(block seam.ContentBlock) (string, error) {
	if len(block.Data) == 0 {
		return block.Text, nil
	}
	if !json.Valid(block.Data) {
		return "", fail("invalid_structured_tool_result")
	}
	if block.Text == "" {
		return string(block.Data), nil
	}
	if !sameJSON([]byte(block.Text), block.Data) {
		return "", fail("structured_tool_result_mirror_mismatch")
	}
	return block.Text, nil
}

func sameJSON(a, b []byte) bool {
	decode := func(raw []byte) (any, error) {
		var value any
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.UseNumber()
		err := decoder.Decode(&value)
		return value, err
	}
	left, leftErr := decode(a)
	right, rightErr := decode(b)
	return leftErr == nil && rightErr == nil && reflect.DeepEqual(left, right)
}
