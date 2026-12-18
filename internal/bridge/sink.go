package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"

	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/resultview"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// PageSink adapts MessageAuthority's event sink to the page channel. The
// channel call is deliberately synchronous: each method posts exactly one
// event and does not queue, reorder, or otherwise retain events.
type PageSink struct {
	ch            seam.PageChannel
	correlationID string
	log           *slog.Logger

	postMu      sync.Mutex
	postFailure atomic.Int64
}

var _ message.Sink = (*PageSink)(nil)

// NewPageSink constructs a sink for one page correlation identity.
func NewPageSink(ch seam.PageChannel, correlationID string, log *slog.Logger) *PageSink {
	if log == nil {
		log = slog.Default()
	}
	return &PageSink{
		ch:            ch,
		correlationID: correlationID,
		log:           log,
	}
}

// PostFailures returns the number of page posts rejected by PageChannel.
func (s *PageSink) PostFailures() int64 {
	return s.postFailure.Load()
}

// Emit implements seam.StreamSink. The event is posted with its delta
// flattened to the page wire shape — see pageStreamView.
func (s *PageSink) Emit(ev seam.StreamEvent) error {
	sequence := ev.Sequence
	s.post(SchemaMessageStream, ev.OperationID, ev.TraceID, &sequence, pageStreamView(ev))
	return nil
}

// pageStreamView renders one stream event for the page: every envelope field
// marshals as-is, but delta is replaced with the FLAT per-event-type payload
// the frontend contract expects (frontend/src/bridge/schemas.ts StreamDelta,
// mirroring the wire contract's tool event payloads: content/reasoning
// deltas carry {text}; tool.started {tool_call_id,name,arguments,action,target};
// tool.completed {tool_call_id,result,error,duration_ms}). JOIN FIX:
// the host side posted seam.StreamEvent verbatim, whose delta is canonical
// {blocks:[...]} — the page's parser returned null for every delta and no
// streamed text or tool row ever rendered. Flattening is presentation for
// the page wire only; the seam event and everything durable keep canonical
// blocks.
func pageStreamView(ev seam.StreamEvent) seam.PageStreamEvent {
	delta := flatDelta(ev)
	if delta != nil && ev.ToolEvent != nil && ev.ToolEvent.Status {
		delta.Status = true
	}
	page := seam.NewPageStreamEvent(ev, delta)
	if ev.ToolEvent != nil {
		// The page reads which call this is from tool_event and everything else
		// from delta. Sending the arguments and the output here too doubled
		// every tool call a page held.
		page.ToolEvent = &seam.ToolStreamPayload{ToolCallID: ev.ToolEvent.ToolCallID, Name: ev.ToolEvent.Name,
			Duration: ev.ToolEvent.Duration, Status: ev.ToolEvent.Status}
	}
	if cause := ev.UnderlyingCause; cause != nil && ev.EventType == seam.StreamToolCompleted {
		// A failed tool's cause repeats its output.
		short := *cause
		short.Message = resultview.Text(cause.Message)
		page.UnderlyingCause = &short
	}
	return page
}

// toolBlockData reads retained legacy host/adapter encodings only when a
// canonical ToolCall/ToolResult is absent. Native Codex items are translated
// at the provider edge and reach canonicalToolDelta instead.
type toolBlockData struct {
	ToolCallID string          `json:"tool_call_id"`
	ID         string          `json:"id"`
	ItemID     string          `json:"item_id"`
	Name       string          `json:"name"`
	Tool       string          `json:"tool"`
	Type       string          `json:"type"`
	Command    string          `json:"command"`
	Arguments  json.RawMessage `json:"arguments"`
	Result     json.RawMessage `json:"result"`
	Content    string          `json:"content"`
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// flatDelta builds the flat page payload for ev. Unknown or absent content
// yields nil, which the page treats as an opaque lifecycle delta.
func flatDelta(ev seam.StreamEvent) *seam.PageStreamDelta {
	if payload, ok := canonicalToolDelta(ev); ok {
		return payload
	}
	switch ev.EventType {
	case seam.StreamContentDelta, seam.StreamReasoningDelta:
		text := joinDeltaText(ev.Delta)
		return &seam.PageStreamDelta{Text: &text, Images: generatedDeltaImages(ev.Delta)}
	case seam.StreamToolProgress:
		callID, note := providerItem(ev), joinDeltaText(ev.Delta)
		if ev.ToolEvent != nil {
			callID = firstNonEmpty(string(ev.ToolEvent.ToolCallID), callID)
			note = firstNonEmpty(ev.ToolEvent.Note, note)
		}
		return &seam.PageStreamDelta{ToolCallID: &callID, Note: &note}
	case seam.StreamToolStarted:
		d := decodeToolBlock(ev)
		callID := firstNonEmpty(d.ToolCallID, d.ID, d.ItemID, providerItem(ev))
		name := firstNonEmpty(d.Name, d.Tool, d.Type, firstBlockText(ev.Delta))
		args := d.Arguments
		if len(args) == 0 && d.Command != "" {
			args, _ = json.Marshal(d.Command)
		}
		summary := tools.SummarizeToolCall(name, args)
		return &seam.PageStreamDelta{ToolCallID: &callID, Name: &name, Arguments: argumentsOrNull(args),
			Action: &summary.Action, Target: &summary.Target}
	case seam.StreamToolCompleted:
		d := decodeToolBlock(ev)
		callID := firstNonEmpty(d.ToolCallID, d.ID, d.ItemID, providerItem(ev))
		payload := &seam.PageStreamDelta{ToolCallID: &callID}
		if ev.UnderlyingCause != nil {
			payload.Error = &seam.PageToolError{Code: "tool-error", Message: ev.UnderlyingCause.Message}
			return payload
		}
		switch {
		case d.Content != "":
			payload.Result, _ = json.Marshal(d.Content)
		case len(d.Result) > 0:
			payload.Result = d.Result
		default:
			if text := firstBlockText(ev.Delta); text != "" {
				payload.Result, _ = json.Marshal(text)
			}
		}
		if len(payload.Result) == 0 {
			payload.Result = json.RawMessage("null")
		}
		return payload
	default:
		return nil
	}
}

// argumentsOrNull keeps tool.started's arguments key present (null when the
// model supplied none), as the page has always received it.
func argumentsOrNull(args json.RawMessage) json.RawMessage {
	if len(args) == 0 {
		return json.RawMessage("null")
	}
	return args
}

// decodeToolBlock reads the first tool block's Data payload off ev's delta.
func decodeToolBlock(ev seam.StreamEvent) toolBlockData {
	var d toolBlockData
	if ev.Delta == nil {
		return d
	}
	for _, b := range ev.Delta.Blocks {
		if len(b.Data) == 0 {
			continue
		}
		if err := json.Unmarshal(b.Data, &d); err == nil {
			return d
		}
	}
	return d
}

func joinDeltaText(c *seam.Content) string {
	if c == nil {
		return ""
	}
	out := ""
	for _, b := range c.Blocks {
		out += b.Text
	}
	return out
}

func firstBlockText(c *seam.Content) string {
	if c == nil {
		return ""
	}
	for _, b := range c.Blocks {
		if b.Text != "" {
			return b.Text
		}
	}
	return ""
}

func providerItem(ev seam.StreamEvent) string {
	if ev.ProviderItemID == nil {
		return ""
	}
	return *ev.ProviderItemID
}

// Accepted delivers the synchronous acceptance event.
func (s *PageSink) Accepted(ev seam.Accepted) error {
	s.post(SchemaMessageAccepted, ev.OperationID, ev.TraceID, nil, ev)
	return nil
}

// Result delivers the terminal result event.
func (s *PageSink) Result(ev seam.Result) error {
	s.post(SchemaMessageResult, ev.OperationID, ev.TraceID, nil, ev)
	return nil
}

// Error delivers a typed error event.
func (s *PageSink) Error(ev seam.ErrorEvent) error {
	s.post(SchemaMessageError, ev.OperationID, ev.TraceID, nil, ev)
	return nil
}

// post makes one best-effort page post. postMu protects the PageChannel call
// because a provider adapter may emit from more than one goroutine; it is a
// serializer, not an event buffer. A failed post is intentionally swallowed:
// seam.StreamSink defines a returned error as undelivered
// (internal/seam/ports.go:74-76), while MessageAuthority propagates sink errors
// from Send (internal/message/send.go:52-57); terminal receipt emission logs
// sink errors and continues (internal/message/receipt.go:192-205).
func (s *PageSink) post(schema string, operationID, traceID seam.OpaqueID, sequence *int64, ev any) {
	s.postMu.Lock()
	defer s.postMu.Unlock()

	kind, payload := OutboundWire(KindEvent, schema, s.correlationID, ev)
	if err := s.ch.PostToPage(seam.ModuleBrowser, kind, payload); err != nil {
		s.postFailure.Add(1)
		if errors.Is(err, io.ErrClosedPipe) {
			s.log.Info("bridge.page_closed",
				slog.String(seam.LogKeyModule, string(seam.ModuleBridge)),
				slog.String(seam.LogKeyOperationID, string(operationID)),
				slog.String(seam.LogKeyTraceID, string(traceID)),
				slog.String("decision", "page_closed"), slog.String("cause", "io.ErrClosedPipe"),
				slog.String("schema", schema))
			return
		}
		s.log.Error("bridge.page_event.post_failed",
			slog.String(seam.LogKeyModule, string(seam.ModuleBridge)),
			slog.String(seam.LogKeyOperationID, string(operationID)),
			slog.String(seam.LogKeyTraceID, string(traceID)),
			slog.String("schema", schema),
			slog.String("error_type", fmt.Sprintf("%T", err)),
			slog.Any("error", err),
		)
		return
	}

	if !s.log.Enabled(context.Background(), slog.LevelDebug) {
		return
	}
	bytes := 0
	if encoded, err := json.Marshal(payload); err == nil {
		bytes = len(encoded)
	}
	attrs := []any{
		slog.String(seam.LogKeyModule, string(seam.ModuleBridge)),
		slog.String(seam.LogKeyOperationID, string(operationID)),
		slog.String(seam.LogKeyTraceID, string(traceID)),
		slog.String("schema", schema),
		slog.Int("bytes", bytes),
	}
	if sequence != nil {
		attrs = append(attrs, slog.Int64("sequence", *sequence))
	}
	s.log.Debug("bridge.page_event.posted", attrs...)
}
