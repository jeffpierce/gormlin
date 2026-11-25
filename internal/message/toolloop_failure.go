package message

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"strconv"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

const repeatedToolFailureLimit = 3

type toolFailureRun struct {
	fingerprint string
	count       int
}

func (r *toolFailureRun) observe(call tools.ToolCall, result tools.ToolResult) (int, bool) {
	fingerprint, failed := toolFailureFingerprint(call, result)
	if !failed {
		*r = toolFailureRun{}
		return 0, false
	}
	if fingerprint != r.fingerprint {
		r.fingerprint, r.count = fingerprint, 0
	}
	r.count++
	return r.count, r.count >= repeatedToolFailureLimit
}

// toolFailureFingerprint compares semantic arguments and the exact failure
// rendering while keeping all payload bytes out of logs and event fields.
func toolFailureFingerprint(call tools.ToolCall, result tools.ToolResult) (string, bool) {
	if !result.IsError {
		return "", false
	}
	args := canonicalToolArguments(call.Arguments)
	failure := struct {
		Content   string           `json:"content"`
		Blocks    []tools.Block    `json:"blocks,omitempty"`
		Canonical *seam.ToolResult `json:"canonical,omitempty"`
	}{Content: result.Content, Blocks: result.Blocks}
	if result.Canonical != nil {
		canonical := *result.Canonical
		canonical.ToolCallID = ""
		canonical.DurationMS, canonical.StartedAt, canonical.CompletedAt = nil, nil, nil
		failure.Canonical = &canonical
	}
	failureBytes, err := json.Marshal(failure)
	if err != nil {
		failureBytes = []byte(result.Content)
	}
	identity, err := json.Marshal(struct {
		Tool      string `json:"tool"`
		Arguments string `json:"arguments"`
		Failure   string `json:"failure"`
	}{Tool: call.Name, Arguments: args, Failure: string(failureBytes)})
	if err != nil {
		return "", false
	}
	sum := sha256.Sum256(identity)
	return hex.EncodeToString(sum[:]), true
}

func canonicalToolArguments(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return ""
	}
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.UseNumber()
	var value any
	if decoder.Decode(&value) != nil {
		return string(trimmed)
	}
	var trailing any
	if decoder.Decode(&trailing) != io.EOF {
		return string(trimmed)
	}
	canonical, err := json.Marshal(value)
	if err != nil {
		return string(trimmed)
	}
	return string(canonical)
}

func repeatedToolFailureNotice(toolName string, count int) string {
	return "The model repeated the same failing " + safeToolLabel(toolName) + " call " + strconv.Itoa(count) + " times; stopped to avoid a loop."
}

func safeToolLabel(toolName string) string {
	label := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '.' || r == '-' {
			return r
		}
		return '_'
	}, toolName)
	if label == "" {
		label = "unknown_tool"
	}
	if len(label) > 80 {
		label = label[:80]
	}
	return label
}
