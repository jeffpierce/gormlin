package mcpresult

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Filter the already-scanned object, not its operator copy. Copy members in
// order, including repeated names, without round-tripping values via float64.
func modelMeta(raw []byte) ([]byte, error) {
	if len(raw) == 0 || raw[0] != '{' {
		return raw, nil
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if _, err := d.Token(); err != nil {
		return nil, err
	}
	var out bytes.Buffer
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return nil, err
		}
		var value json.RawMessage
		if err := d.Decode(&value); err != nil {
			return nil, err
		}
		if strings.HasPrefix(key.(string), "io.modelcontextprotocol/") {
			continue
		}
		if out.Len() == 0 {
			out.WriteByte('{')
		} else {
			out.WriteByte(',')
		}
		name, err := json.Marshal(key)
		if err != nil {
			return nil, err
		}
		out.Write(name)
		out.WriteByte(':')
		out.Write(value)
	}
	if out.Len() == 0 {
		return nil, nil
	}
	out.WriteByte('}')
	return out.Bytes(), nil
}

// Compare before invisible-character removal. Duplicate object members are
// ambiguous; never drop a block on a last-key-wins or rounded-number match.
func exactJSON(raw []byte) (any, bool) {
	if !json.Valid(raw) {
		return nil, false
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	return jsonValue(d)
}

func jsonValue(d *json.Decoder) (any, bool) {
	token, err := d.Token()
	if err != nil {
		return nil, false
	}
	switch token {
	case json.Delim('{'):
		object := map[string]any{}
		for d.More() {
			key, err := d.Token()
			if err != nil {
				return nil, false
			}
			name := key.(string)
			if _, exists := object[name]; exists {
				return nil, false
			}
			value, ok := jsonValue(d)
			if !ok {
				return nil, false
			}
			object[name] = value
		}
		_, err = d.Token()
		return object, err == nil
	case json.Delim('['):
		var array []any
		for d.More() {
			value, ok := jsonValue(d)
			if !ok {
				return nil, false
			}
			array = append(array, value)
		}
		_, err = d.Token()
		return array, err == nil
	default:
		return token, true
	}
}

func repeatsStructured(block remoteBlock, structured any) bool {
	if structured == nil || block.Type != "text" {
		return false
	}
	value, ok := exactJSON([]byte(block.Text))
	return ok && reflect.DeepEqual(value, structured)
}

// Bind the decision before hydration can replace an attachment with text.
// Only plain framed text is guaranteed to reach every provider intact.
func modelView(blocks []seam.ContentBlock, metadata map[string]any) map[string]any {
	framed, complete := false, true
	for key := range metadata {
		if strings.HasSuffix(key, "_retained_in") || key == "content_blocks_retained_from" {
			complete = false
		}
	}
	for _, b := range blocks {
		if b.Type == seam.ContentBlockText && b.Text != "" {
			framed = true
		}
		if b.Type != seam.ContentBlockText && !(b.Type == seam.ContentBlockResource && b.URI == "" && b.Text != "") {
			complete = false
		}
		if retainedFields(b.Data) {
			complete = false
		}
	}
	return map[string]any{"complete": complete, "framed": framed}
}

func retainedFields(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return true
	}
	for k := range fields {
		if strings.HasSuffix(k, "_retained_in") {
			return true
		}
	}
	return false
}
