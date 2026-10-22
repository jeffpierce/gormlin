package ollama

import (
	"bytes"
	"encoding/json"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The host's toolblocks.go retains legacy mirrors beside the canonical typed
// fields. Check those mirrors rather than treating their presence as new input.
func validateCallMirror(b seam.ContentBlock) error {
	if b.Text != "" && b.Text != b.ToolCall.Name {
		return fail("tool_call_label_mismatch")
	}
	if len(b.Data) == 0 {
		return nil
	}
	var mirror seam.ToolCall
	if json.Unmarshal(b.Data, &mirror) != nil || mirror.ID != b.ToolCall.ID || mirror.IDSource != b.ToolCall.IDSource || mirror.Name != b.ToolCall.Name || mirror.Index != b.ToolCall.Index || !sameJSON(mirror.Arguments, b.ToolCall.Arguments) {
		return fail("tool_call_mirror_mismatch")
	}
	return nil
}

func validateResultMirror(b seam.ContentBlock) error {
	if len(b.Data) == 0 {
		return nil
	}
	var mirror struct {
		ToolCallID seam.OpaqueID `json:"tool_call_id"`
		IsError    bool          `json:"is_error"`
		Content    string        `json:"content"`
	}
	if json.Unmarshal(b.Data, &mirror) != nil || mirror.ToolCallID != b.ToolResult.ToolCallID || mirror.IsError != b.ToolResult.IsError || mirror.Content != b.Text {
		return fail("tool_result_mirror_mismatch")
	}
	return nil
}

func canonicalText(b seam.ContentBlock) (string, error) {
	if len(b.Data) == 0 {
		return b.Text, nil
	}
	if !json.Valid(b.Data) {
		return "", fail("invalid_structured_text")
	}
	if b.Text == "" {
		return string(b.Data), nil
	}
	if !sameJSON([]byte(b.Text), b.Data) {
		return "", fail("structured_text_mirror_mismatch")
	}
	return b.Text, nil
}

func sameJSON(a, b []byte) bool {
	decode := func(raw []byte) (any, error) {
		var value any
		d := json.NewDecoder(bytes.NewReader(raw))
		d.UseNumber()
		err := d.Decode(&value)
		return value, err
	}
	if !json.Valid(a) || !json.Valid(b) {
		return false
	}
	av, ae := decode(a)
	bv, be := decode(b)
	return ae == nil && be == nil && reflect.DeepEqual(av, bv)
}
