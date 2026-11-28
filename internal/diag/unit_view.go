package diag

import (
	"log/slog"
	"strings"
)

// handlerOp is one WithAttrs (attrs) or WithGroup (group) call on a Handler.
type handlerOp struct {
	group string
	attrs []slog.Attr
}

func withOp(ops []handlerOp, op handlerOp) []handlerOp {
	return append(append(make([]handlerOp, 0, len(ops)+1), ops...), op)
}

// unitView is h as it writes a unit event: the same filter state and sinks,
// rebuilt from the root so the event's canonical keys are each written once,
// with the event's value, and stay at the top level. A derived logger's
// context before its first group is kept, less any key in canonical; context
// from that group on comes back as extra, a group attribute the caller adds
// to the record, so it stays nested as the logger had it. A logger key or
// group that would read as a canonical one (the same name, or a dotted name
// under one, which the text sink prints alike) gets a "_" after its first
// segment, so "cause" becomes "cause_" and "cause.code" "cause_.code".
func (h *Handler) unitView(canonical map[string]bool) (view *Handler, extra []slog.Attr) {
	if len(h.ops) == 0 {
		return h, nil
	}
	v := *h
	v.next = append([]slog.Handler(nil), h.root...)
	i := 0
	for ; i < len(h.ops) && h.ops[i].group == ""; i++ {
		kept := make([]slog.Attr, 0, len(h.ops[i].attrs))
		for _, a := range h.ops[i].attrs {
			if !canonical[a.Key] {
				a.Key = clearOf(canonical, a.Key)
				kept = append(kept, a)
			}
		}
		if len(kept) == 0 {
			continue
		}
		for j, sink := range v.next {
			if sink != nil {
				v.next[j] = sink.WithAttrs(kept)
			}
		}
	}
	extra = nestedOps(h.ops[i:])
	for j := range extra {
		extra[j].Key = clearOf(canonical, extra[j].Key)
	}
	return &v, extra
}

// clearOf returns key, or key with "_" after its first dotted segment while
// that segment names a canonical key.
func clearOf(canonical map[string]bool, key string) string {
	head, rest, dotted := strings.Cut(key, ".")
	for canonical[head] {
		head += "_"
	}
	if dotted {
		return head + "." + rest
	}
	return head
}

// nestedOps turns the calls from a WithGroup on into the group attribute
// they would have produced: each group holds the attrs after it and the next
// group.
func nestedOps(ops []handlerOp) []slog.Attr {
	if len(ops) == 0 {
		return nil
	}
	var inner []any
	j := 1
	for ; j < len(ops) && ops[j].group == ""; j++ {
		for _, a := range ops[j].attrs {
			inner = append(inner, a)
		}
	}
	for _, a := range nestedOps(ops[j:]) {
		inner = append(inner, a)
	}
	return []slog.Attr{slog.Group(ops[0].group, inner...)}
}

func attrKeys(attrs []slog.Attr) map[string]bool {
	keys := make(map[string]bool, len(attrs))
	for _, a := range attrs {
		keys[a.Key] = true
	}
	return keys
}
