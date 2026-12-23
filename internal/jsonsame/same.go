// Package jsonsame compares JSON values without rounding numbers or collapsing duplicate keys.
package jsonsame

import (
	"bytes"
	"encoding/json"
	"reflect"
)

// Same reports whether two valid JSON values agree, ignoring whitespace,
// string escape spelling and object order. Numbers must match lexically;
// duplicate object keys anywhere in either value always return false.
func Same(a, b []byte) bool {
	left, ok := exactJSON(a)
	if !ok {
		return false
	}
	right, ok := exactJSON(b)
	return ok && reflect.DeepEqual(left, right)
}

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
