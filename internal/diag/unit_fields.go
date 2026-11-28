package diag

import (
	"encoding/json"
	"log/slog"
	"strings"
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
// Text gets the operator-summary scrub cause text gets, then the bound. A
// group, map, slice or struct is projected (unit_project.go): walked by key,
// bounded, with every nested hidden key's value replaced, then rendered as
// JSON and scrubbed the same way. ok is false when the value could not be
// rendered at all; the field is then kept with a fixed marker so its absence
// is visible.
func scalarAttr(a slog.Attr) (out slog.Attr, ok bool) {
	defer func() {
		if recover() != nil {
			out, ok = slog.String(a.Key, unrenderableValue), false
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
		var p projector
		return slog.String(a.Key, safeSummaryText(jsonText(p.group(v.Group(), 0)), maxValueBytes)), true
	}
	var p projector
	tree := p.project(v.Any())
	if text, isText := tree.(string); isText {
		return slog.String(a.Key, safeSummaryText(text, maxValueBytes)), true
	}
	return slog.String(a.Key, safeSummaryText(jsonText(tree), maxValueBytes)), true
}

// jsonText renders a projected tree, leaving < > & as they are so markers
// read as written.
func jsonText(v any) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if enc.Encode(v) != nil {
		return unrenderableValue
	}
	return strings.TrimSuffix(b.String(), "\n")
}
