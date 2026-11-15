package openai

import (
	"context"
	"fmt"
	"log/slog"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// seen tallies one SSE event type. handled says whether the parser has a
// case for it; unhandled types are reported separately by name.
func (o *dispatchObs) seen(eventType string, handled bool) {
	if o == nil {
		return
	}
	if eventType == "" {
		eventType = "(empty)"
	}
	o.events[eventType]++
	if handled {
		o.handled[eventType] = true
	}
}

func errorTypeName(err error) string { return fmt.Sprintf("%T", err) }

func sortedAttrs(m map[string]int, skip func(string) bool) []any {
	keys := make([]string, 0, len(m))
	for k := range m {
		if skip == nil || !skip(k) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	attrs := make([]any, 0, len(keys))
	for _, k := range keys {
		attrs = append(attrs, slog.Int(k, m[k]))
	}
	return attrs
}

// streamSummary logs the per-dispatch tallies once, at stream end or error.
func (o *dispatchObs) streamSummary(ctx context.Context, err error) {
	if !o.debugEnabled(ctx) {
		return
	}
	unhandled := map[string]int{}
	for k, c := range o.events {
		if !o.handled[k] {
			unhandled[k] = c
		}
	}
	o.log.DebugContext(ctx, "openai stream event tally", "receipt", true, "failed", err != nil,
		"event_total", o.totalEvents(), "distinct_types", len(o.events),
		"unhandled_types", len(unhandled),
		"events", slog.GroupValue(attrsToSlog(sortedAttrs(o.events, nil))...),
		"unhandled", slog.GroupValue(attrsToSlog(sortedAttrs(unhandled, nil))...))
	if o.sink != nil {
		o.sink.log(ctx, o.log)
	}
}

func attrsToSlog(in []any) []slog.Attr {
	out := make([]slog.Attr, 0, len(in))
	for _, a := range in {
		out = append(out, a.(slog.Attr))
	}
	return out
}

// countingSink wraps the real sink and tallies what was actually delivered.
type countingSink struct {
	inner                          seam.StreamSink
	byType                         map[string]int
	reasoningDeltas, reasoningByte int
	contentDeltas, contentBytes    int
	toolStarted                    int
	failedEmits                    int
}

func newCountingSink(inner seam.StreamSink) *countingSink {
	return &countingSink{inner: inner, byType: map[string]int{}}
}

func (c *countingSink) Emit(ev seam.StreamEvent) error {
	err := c.inner.Emit(ev)
	if err != nil {
		c.failedEmits++
		return err
	}
	c.byType[string(ev.EventType)]++
	size := 0
	if ev.Delta != nil {
		for _, b := range ev.Delta.Blocks {
			size += len(b.Text)
		}
	}
	switch ev.EventType {
	case seam.StreamReasoningDelta:
		c.reasoningDeltas++
		c.reasoningByte += size
	case seam.StreamContentDelta:
		c.contentDeltas++
		c.contentBytes += size
	case seam.StreamToolStarted:
		c.toolStarted++
	}
	return nil
}

func (c *countingSink) log(ctx context.Context, log *slog.Logger) {
	log.DebugContext(ctx, "openai emitted to sink", "receipt", true,
		"reasoning_delta_events", c.reasoningDeltas, "reasoning_delta_bytes", c.reasoningByte,
		"content_delta_events", c.contentDeltas, "content_delta_bytes", c.contentBytes,
		"tool_started_events", c.toolStarted, "failed_emits", c.failedEmits,
		"by_event_type", slog.GroupValue(attrsToSlog(sortedAttrs(c.byType, nil))...))
}
