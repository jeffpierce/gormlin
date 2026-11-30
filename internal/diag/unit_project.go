package diag

import (
	"encoding"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"reflect"
	"strconv"
)

// A structured field (a group, map, slice, array or struct) is projected into
// a JSON-ready tree by a walk that never formats a value it has not looked at
// by key: every member's key is checked (hiddenFieldKey) before its value is
// read, at every depth. The walk is bounded: maxFieldDepth levels and
// maxFieldNodes values in all, each text cut to maxValueBytes before the
// final scrub and bound; past a bound a member reads "<truncated>". A value
// the walk cannot read (a channel, a func, a method that panics) reads
// "<unrenderable>", never %+v. Bytes are counted, not shown, since they are
// usually a body.
const (
	maxFieldDepth = 8
	maxFieldNodes = 128

	truncatedValue    = "<truncated>"
	unrenderableValue = "<unrenderable>"
)

var (
	errorType     = reflect.TypeFor[error]()
	textMarshaler = reflect.TypeFor[encoding.TextMarshaler]()
	jsonMarshaler = reflect.TypeFor[json.Marshaler]()
	stringerType  = reflect.TypeFor[fmt.Stringer]()
)

type projector struct{ nodes int }

// project returns v's tree: a string, number, bool, nil, map or slice.
func (p *projector) project(v any) any { return p.value(reflect.ValueOf(v), 0) }

func (p *projector) group(attrs []slog.Attr, depth int) any {
	tree := make(map[string]any, len(attrs))
	for _, a := range attrs {
		if !p.take(depth) {
			tree[a.Key] = truncatedValue
			break
		}
		if hiddenFieldKey(a.Key) {
			tree[a.Key] = redactedValue
			continue
		}
		v := a.Value.Resolve()
		switch v.Kind() {
		case slog.KindGroup:
			tree[a.Key] = p.group(v.Group(), depth+1)
		case slog.KindAny:
			tree[a.Key] = p.value(reflect.ValueOf(v.Any()), depth+1)
		case slog.KindString:
			tree[a.Key] = preCut(v.String(), maxValueBytes)
		default:
			tree[a.Key] = v.Any()
		}
	}
	return tree
}

func (p *projector) take(depth int) bool {
	if depth > maxFieldDepth || p.nodes >= maxFieldNodes {
		return false
	}
	p.nodes++
	return true
}

func (p *projector) value(v reflect.Value, depth int) (out any) {
	defer func() {
		if recover() != nil {
			out = unrenderableValue
		}
	}()
	if !v.IsValid() {
		return nil
	}
	if !p.take(depth) {
		return truncatedValue
	}
	for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
		if v.IsNil() {
			return nil
		}
		v = v.Elem()
	}
	if text, ok := methodText(v); ok {
		return preCut(text, maxValueBytes)
	}
	if v.CanInterface() && v.Type().Implements(jsonMarshaler) {
		return p.marshaled(v.Interface().(json.Marshaler), depth)
	}
	switch v.Kind() {
	case reflect.String:
		return preCut(v.String(), maxValueBytes)
	case reflect.Bool:
		return v.Bool()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return v.Int()
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return v.Uint()
	case reflect.Float32, reflect.Float64:
		if f := v.Float(); !math.IsNaN(f) && !math.IsInf(f, 0) {
			return f
		}
		return strconv.FormatFloat(v.Float(), 'g', -1, 64)
	case reflect.Slice, reflect.Array:
		if v.Type().Elem().Kind() == reflect.Uint8 {
			return "<" + strconv.Itoa(v.Len()) + " bytes>"
		}
		items := make([]any, 0, min(v.Len(), maxFieldNodes))
		for i := 0; i < v.Len(); i++ {
			item := p.value(v.Index(i), depth+1)
			items = append(items, item)
			if item == truncatedValue {
				break
			}
		}
		return items
	case reflect.Map:
		return p.mapping(v, depth)
	case reflect.Struct:
		tree := map[string]any{}
		p.fields(v, depth, tree)
		return tree
	}
	if v.CanInterface() && v.Type().Implements(stringerType) {
		return preCut(v.Interface().(fmt.Stringer).String(), maxValueBytes)
	}
	return unrenderableValue
}

// methodText is the text an error or a text marshaler gives for itself; a
// Stringer counts only for a value with no members of its own to walk.
func methodText(v reflect.Value) (string, bool) {
	if !v.CanInterface() {
		return "", false
	}
	t := v.Type()
	switch {
	case t.Implements(errorType):
		return v.Interface().(error).Error(), true
	case t.Implements(textMarshaler):
		b, err := v.Interface().(encoding.TextMarshaler).MarshalText()
		if err != nil {
			return unrenderableValue, true
		}
		return string(b), true
	}
	switch v.Kind() {
	case reflect.Struct, reflect.Map, reflect.Slice, reflect.Array:
		return "", false
	}
	if t.Implements(stringerType) {
		return v.Interface().(fmt.Stringer).String(), true
	}
	return "", false
}

func (p *projector) marshaled(m json.Marshaler, depth int) any {
	b, err := m.MarshalJSON()
	if err != nil || len(b) > 4*maxValueBytes {
		return unrenderableValue
	}
	var tree any
	if json.Unmarshal(b, &tree) != nil {
		return unrenderableValue
	}
	return p.hidden(tree, depth)
}

// hidden applies the key rule and the bounds to a tree a MarshalJSON gave.
func (p *projector) hidden(v any, depth int) any {
	switch t := v.(type) {
	case map[string]any:
		keys := sortedKeys(t)
		out := make(map[string]any, len(keys))
		for _, k := range keys {
			switch {
			case !p.take(depth + 1):
				out[k] = truncatedValue
				return out
			case hiddenFieldKey(k):
				out[k] = redactedValue
			default:
				out[k] = p.hidden(t[k], depth+1)
			}
		}
		return out
	case []any:
		out := make([]any, 0, len(t))
		for _, item := range t {
			if !p.take(depth + 1) {
				return append(out, truncatedValue)
			}
			out = append(out, p.hidden(item, depth+1))
		}
		return out
	case string:
		return preCut(t, maxValueBytes)
	}
	return v
}
