package anthropic

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const maxSSELineBytes = 8 << 20

// StreamResult is terminal summary; ToolCalls and StopReason are seam-toolcall stand-ins.
type StreamResult struct {
	ProviderSession   *seam.ProviderSession
	AssistantContent  *seam.Content
	StopReason        string
	ToolCalls         []ToolCall
	Usage             *seam.Usage
	TerminalEventType seam.StreamEventType
	// ThinkingDropped counts replayed thinking blocks Anthropic reported
	// dropping (input_transformations thinking_dropped) before generating.
	ThinkingDropped int
	// ServedModel is the model id message_start reported.
	ServedModel string
}

type SSECodec struct {
	base seam.StreamEvent
	log  *slog.Logger
}

func NewSSECodec(log *slog.Logger) *SSECodec {
	if log == nil {
		log = slog.Default()
	}
	return &SSECodec{log: log}
}

// Decode implements the adapter's StreamCodec edge; SSE error means failed, not HTTP-200 completion.
func (c SSECodec) Decode(ctx context.Context, body io.Reader, streamID seam.OpaqueID, sink seam.StreamSink) (StreamResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if body == nil {
		return StreamResult{}, &SSEError{Event: "scan", Cause: fmt.Errorf("nil response body")}
	}
	if sink == nil {
		return StreamResult{}, &SSEError{Event: "emit", Cause: fmt.Errorf("nil stream sink")}
	}
	if err := ctx.Err(); err != nil {
		return StreamResult{}, err
	}

	state := newStreamState(ctx, c, streamID, sink)
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 32*1024), maxSSELineBytes)
	var frame sseFrame
	flush := func() error {
		if !frame.hasData() {
			frame.reset()
			return nil
		}
		name, data := frame.event, frame.data()
		frame.reset()
		if strings.TrimSpace(data) == "[DONE]" {
			state.log.DebugContext(ctx, "anthropic.sse.done_marker")
			return nil
		}
		if name == "" {
			var header struct {
				Type string `json:"type"`
			}
			if err := json.Unmarshal([]byte(data), &header); err != nil {
				return &SSEError{Event: "event_type", Cause: err}
			}
			name = header.Type
		}
		if name == "" {
			return &SSEError{Event: "event_type", Cause: fmt.Errorf("SSE frame has no event type")}
		}
		state.unit.Count("sse_frames", 1)
		return state.handleEvent(name, []byte(data))
	}

	for scanner.Scan() {
		// Reference fast path: stream.go:66-69 checks ctx.Done in the loop.
		if err := ctx.Err(); err != nil {
			return state.result(), err
		}
		line := scanner.Text()
		if line == "" {
			if err := flush(); err != nil {
				return state.result(), err
			}
			if state.terminal {
				return state.result(), state.terminalErr
			}
			continue
		}
		if err := frame.accept(line); err != nil {
			return state.result(), &SSEError{Event: "frame", Cause: err}
		}
	}
	if err := ctx.Err(); err != nil {
		return state.result(), err
	}
	if err := scanner.Err(); err != nil {
		return state.result(), &SSEError{Event: "scan", Cause: err}
	}
	if frame.hasData() {
		if err := flush(); err != nil {
			return state.result(), err
		}
	}
	if state.terminal {
		return state.result(), state.terminalErr
	}
	if err := ctx.Err(); err != nil {
		return state.result(), err
	}

	// The reply stream ended without a terminal event; the attempt's event
	// takes its cause from this error.
	state.unit.Set("sse.terminal_lost", true)
	return state.result(), &StreamTerminalError{}
}

type sseFrame struct {
	event   string
	payload strings.Builder
}

func (f *sseFrame) accept(line string) error {
	field, value, hasValue := strings.Cut(line, ":")
	if hasValue && strings.HasPrefix(value, " ") {
		value = value[1:]
	}
	switch field {
	case "event":
		f.event = value
	case "data":
		separator := 0
		if f.payload.Len() > 0 {
			separator = 1
		}
		if len(value) > maxSSELineBytes-f.payload.Len()-separator {
			return &StreamBoundError{Resource: "frame_data", Limit: maxSSELineBytes}
		}
		if f.payload.Len() > 0 {
			f.payload.WriteByte('\n')
		}
		f.payload.WriteString(value)
	case "", "id", "retry":
	default:
	}
	return nil
}

func (f *sseFrame) hasData() bool { return f.payload.Len() > 0 }
func (f *sseFrame) data() string  { return f.payload.String() }
func (f *sseFrame) reset() {
	f.event = ""
	f.payload.Reset()
}

type streamState struct {
	ctx     context.Context
	codec   SSECodec
	stream  seam.OpaqueID
	sink    seam.StreamSink
	log     *slog.Logger
	unit    *diag.Unit // the attempt this reply belongs to; nil-safe
	seq     int64
	message seam.OpaqueID

	providerSession     *seam.ProviderSession
	stopReason          string
	stopCategory        string
	thinkingDropped     int
	servedModel         string
	observedServiceTier string
	usageFacts          map[string]json.RawMessage
	tools               toolAccumulatorSet
	parts               assistantParts
	toolCalls           []ToolCall
	terminal            bool
	terminalType        seam.StreamEventType
	terminalErr         error
	usageObserver       seam.UsageObserver
	requestID           string
	allowance           *seam.Allowance
}

func newStreamState(ctx context.Context, codec SSECodec, streamID seam.OpaqueID, sink seam.StreamSink) *streamState {
	log := codec.log
	if log == nil {
		log = slog.Default()
	}
	log = log.With(seam.LogKeyModule, string(seam.ModuleProviderAnthropic))
	operationID, traceID := codec.base.OperationID, codec.base.TraceID
	if operationID == "" && traceID == "" {
		operationID, traceID = logIdentityFromContext(ctx)
	}
	if operationID != "" {
		log = log.With(seam.LogKeyOperationID, string(operationID))
	}
	if traceID != "" {
		log = log.With(seam.LogKeyTraceID, string(traceID))
	}
	observer, requestID := usageObserverFromContext(ctx)
	return &streamState{ctx: ctx, unit: diag.UnitFrom(ctx), codec: codec, stream: streamID, sink: sink, log: log,
		usageFacts: make(map[string]json.RawMessage), tools: newToolAccumulatorSet(), parts: newAssistantParts(bindingFromContext(ctx), routeModelFromContext(ctx)),
		usageObserver: observer, requestID: requestID, allowance: allowanceFromContext(ctx)}
}

func (s *streamState) result() StreamResult {
	content := s.parts.canonical
	if content == nil && s.ctx.Err() == context.Canceled {
		content = s.parts.stoppedText()
	}
	return StreamResult{ProviderSession: s.providerSession, AssistantContent: content, StopReason: s.stopReason,
		ToolCalls: append([]ToolCall(nil), s.toolCalls...), Usage: s.usage(), TerminalEventType: s.terminalType,
		ThinkingDropped: s.thinkingDropped, ServedModel: s.servedModel}
}

func (s *streamState) emit(eventType seam.StreamEventType, delta *seam.Content, itemID *string, cause *seam.UnderlyingCause) error {
	if err := s.ctx.Err(); err != nil {
		return err
	}
	sequence := s.seq
	event := s.codec.base
	event.SchemaVersion, event.StreamID, event.Sequence = seam.SchemaStreamEvent, s.stream, sequence
	event.EventType, event.MessageID, event.Delta = eventType, s.message, delta
	event.ProviderItemID, event.Terminal, event.UnderlyingCause = cloneStringPointer(itemID), eventType.Terminal(), cause
	if event.Envelope.CreatedAt.IsZero() {
		event.Envelope.CreatedAt = time.Now()
	}
	if !event.Envelope.Redaction.SecretsExcluded && !event.Envelope.Redaction.BodiesExcluded {
		event.Envelope.Redaction = seam.StandardRedaction()
	}
	if event.Envelope.Causal.EmittedBy == "" {
		event.Envelope.Causal.EmittedBy = string(seam.ModuleProviderAnthropic)
	}
	event.Envelope.Causal.MessageID = s.message
	streamID, sequenceCopy := s.stream, sequence
	event.Envelope.Causal.StreamID, event.Envelope.Causal.Sequence = &streamID, &sequenceCopy
	if err := s.sink.Emit(event); err != nil {
		return &SSEError{Event: string(eventType), Cause: err}
	}
	s.seq++
	return nil
}

func (s *streamState) emitText(eventType seam.StreamEventType, text string) error {
	if text == "" {
		return nil
	}
	content := seam.TextContent(text)
	return s.emit(eventType, &content, nil, nil)
}

func cloneStringPointer(value *string) *string {
	if value == nil {
		return nil
	}
	copyValue := *value
	return &copyValue
}

type SSEError struct {
	Event string
	Cause error
}

func (e *SSEError) Error() string { return "anthropic SSE " + e.Event + " error: " + e.Cause.Error() }
func (e *SSEError) Unwrap() error { return e.Cause }

// SSEProviderError is an Anthropic error event after HTTP 200. Only the
// documented error type is kept: the provider's free-form message can echo
// submitted content and never reaches logs, causes or the transcript.
type SSEProviderError struct{ Type string }

func (e *SSEProviderError) Error() string {
	return fmt.Sprintf("anthropic provider SSE error (%s)", e.Type)
}

type StreamTerminalError struct{}

func (e *StreamTerminalError) Error() string { return "anthropic SSE ended without a terminal event" }
