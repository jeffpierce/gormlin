package gemini

import (
	"bytes"
	"encoding/json"
)

func (p wirePart) MarshalJSON() ([]byte, error) {
	type plain wirePart
	raw, err := json.Marshal(plain(p))
	if err != nil {
		return nil, err
	}
	// An explicit empty text marks a text part that carries only a signature
	// or a thought flag. A part that holds another union member (a signed
	// inlineData image, a function call or response) is that member alone:
	// adding text would set the Part union twice.
	otherMember := rawPresent(p.InlineData) || rawPresent(p.FileData) || rawPresent(p.ExecutableCode) ||
		rawPresent(p.CodeExecutionResult) || p.FunctionResponse != nil
	if p.Text != "" || p.FunctionCall != nil || otherMember || (!p.textPresent && p.ThoughtSignature == "" && !p.Thought) {
		return raw, nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, err
	}
	fields["text"] = json.RawMessage(`""`)
	return json.Marshal(fields)
}

func (p *wirePart) UnmarshalJSON(raw []byte) error {
	type plain wirePart
	var value plain
	if err := json.Unmarshal(raw, &value); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	if text, ok := fields["text"]; ok {
		trimmed := bytes.TrimSpace(text)
		if len(trimmed) == 0 || trimmed[0] != '"' {
			return fail("unsupported_response_part")
		}
	}
	for key := range fields {
		switch key {
		case "text", "thought", "thoughtSignature", "inlineData", "fileData", "executableCode", "codeExecutionResult", "videoMetadata", "functionCall", "functionResponse":
		default:
			return fail("unsupported_response_part")
		}
	}
	*p = wirePart(value)
	_, p.textPresent = fields["text"]
	return nil
}
