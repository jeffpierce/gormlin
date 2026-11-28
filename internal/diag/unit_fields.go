package diag

import (
	"encoding/json"
	"fmt"
	"log/slog"
)

// hiddenFieldKey says a field's value is never written: its key names a
// credential (the JSON redactor's name policy) or text that carries a
// transcript, a prompt or a body (the ring's body policy). The same rule
// applies to the keys inside a group, a map or a struct.
func hiddenFieldKey(key string) bool {
	return sensitiveFieldName(key) || bodyKey(key)
}

// scalarAttr reduces one field to a scalar the sinks cannot fail on. A
// hidden key keeps its key and loses its value, whatever the value's kind.
// Text gets the operator-summary scrub cause text gets, then the bound.
// A group, map, slice or struct is rendered as JSON with every nested hidden
// key's value replaced, then scrubbed the same way; a value JSON cannot
// render is rendered with %+v (a Stringer with its String). ok is false when
// the value could not be rendered at all; the field is then kept with a fixed
// marker so its absence is visible.
func scalarAttr(a slog.Attr) (out slog.Attr, ok bool) {
	defer func() {
		if recover() != nil {
			out, ok = slog.String(a.Key, "<unrenderable>"), false
		}
	}()
	if hiddenFieldKey(a.Key) {
		return slog.String(a.Key, redactedValue), true
	}
	v := a.Value.Resolve() // slog recovers a panicking LogValue into an error value
	switch v.Kind() {
	case slog.KindString:
		return slog.String(a.Key, safeSummaryText(v.String(), maxValueBytes)), true
	case slog.KindInt64, slog.KindUint64, slog.KindFloat64, slog.KindBool, slog.KindDuration:
		return slog.Attr{Key: a.Key, Value: v}, true
	case slog.KindTime:
		return slog.Time(a.Key, v.Time()), true
	case slog.KindGroup:
		return slog.String(a.Key, safeSummaryText(jsonText(groupTree(v.Group())), maxValueBytes)), true
	}
	raw := v.Any()
	if err, isErr := raw.(error); isErr {
		return slog.String(a.Key, safeSummaryText(err.Error(), maxValueBytes)), true
	}
	return slog.String(a.Key, safeSummaryText(renderValue(raw), maxValueBytes)), true
}

func renderValue(raw any) string {
	if s, isStringer := raw.(fmt.Stringer); isStringer {
		return s.String()
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return fmt.Sprintf("%+v", raw)
	}
	var tree any
	if json.Unmarshal(b, &tree) != nil {
		return fmt.Sprintf("%+v", raw)
	}
	return jsonText(hideTree(tree))
}

// groupTree turns a group's attributes into a JSON-ready tree under the
// hidden-key rule.
func groupTree(attrs []slog.Attr) map[string]any {
	tree := make(map[string]any, len(attrs))
	for _, a := range attrs {
		if hiddenFieldKey(a.Key) {
			tree[a.Key] = redactedValue
			continue
		}
		v := a.Value.Resolve()
		switch v.Kind() {
		case slog.KindGroup:
			tree[a.Key] = groupTree(v.Group())
		case slog.KindAny:
			var nested any
			if b, err := json.Marshal(v.Any()); err == nil && json.Unmarshal(b, &nested) == nil {
				tree[a.Key] = hideTree(nested)
			} else {
				tree[a.Key] = fmt.Sprintf("%+v", v.Any())
			}
		default:
			tree[a.Key] = v.Any()
		}
	}
	return tree
}

func hideTree(v any) any {
	switch t := v.(type) {
	case map[string]any:
		for k, inner := range t {
			if hiddenFieldKey(k) {
				t[k] = redactedValue
			} else {
				t[k] = hideTree(inner)
			}
		}
	case []any:
		for i := range t {
			t[i] = hideTree(t[i])
		}
	}
	return v
}

func jsonText(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprintf("%+v", v)
	}
	return string(b)
}
