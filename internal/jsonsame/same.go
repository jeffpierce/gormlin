// Package jsonsame compares JSON values without rounding numbers.
package jsonsame

import (
	"bytes"
	"encoding/json"
	"reflect"
)

// Same reports whether two valid JSON values agree, ignoring whitespace,
// string escape spelling and object order. Numbers must match lexically.
func Same(a, b []byte) bool {
	left, ok := exactJSON(a)
	if !ok {
		return false
	}
	right, ok := exactJSON(b)
	return ok && reflect.DeepEqual(left, right)
}

func exactJSON(raw []byte) (value any, ok bool) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	err := d.Decode(&value)
	return value, err == nil && json.Valid(raw)
}
