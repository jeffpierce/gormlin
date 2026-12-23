package contextplan

import (
	"bytes"
	"encoding/json"
	"reflect"
	"slices"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// resultOnce changes only the summary projection, never transcript or dispatch bytes.
func resultOnce(b seam.ContentBlock) seam.ContentBlock {
	if b.Type != seam.ContentBlockToolResult || b.ToolResult == nil {
		return b
	}
	result := *b.ToolResult
	result.Content.Blocks = slices.Clone(result.Content.Blocks)
	for i, part := range result.Content.Blocks {
		if part.Type != seam.ContentBlockText || part.Text == "" {
			continue
		}
		if repeatsJSON(part.Text, part.Data) {
			result.Content.Blocks[i].Data = nil
		}
		if repeatsJSON(part.Text, result.StructuredContent) {
			result.StructuredContent = nil
		}
	}
	b.ToolResult = &result
	return b
}

func repeatsJSON(text string, raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	if text == string(raw) {
		return json.Valid(raw)
	}
	// A saved RawMessage may have different escaping, whitespace or key order.
	// Don't round large IDs through float64 or collapse duplicate object keys.
	a, ok := sourceJSON([]byte(text))
	if !ok {
		return false
	}
	b, ok := sourceJSON(raw)
	return ok && reflect.DeepEqual(a, b)
}

func sourceJSON(raw []byte) (any, bool) {
	if !json.Valid(raw) {
		return nil, false
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	return sourceValue(d)
}

func sourceValue(d *json.Decoder) (any, bool) {
	tok, err := d.Token()
	if err != nil {
		return nil, false
	}
	switch tok {
	case json.Delim('{'):
		obj := map[string]any{}
		for d.More() {
			key, err := d.Token()
			if err != nil {
				return nil, false
			}
			name := key.(string)
			if _, dup := obj[name]; dup {
				return nil, false
			}
			value, ok := sourceValue(d)
			if !ok {
				return nil, false
			}
			obj[name] = value
		}
		_, err = d.Token()
		return obj, err == nil
	case json.Delim('['):
		var arr []any
		for d.More() {
			value, ok := sourceValue(d)
			if !ok {
				return nil, false
			}
			arr = append(arr, value)
		}
		_, err = d.Token()
		return arr, err == nil
	default:
		return tok, true
	}
}
