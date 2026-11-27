package anthropic

import (
	"context"
	"io"
	"log/slog"
	"net/http"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RequestCodec builds the wire request body for one dispatch: model,
// max_tokens, messages, system blocks, tools, and stream, all as distinct
// fields (see doc.go). Implemented by the
// sibling leaf anthropic-request. That leaf is NOT imported here — the join
// wires a concrete RequestCodec into NewAdapter once both leaves land — so
// this interface is the seam, not a dependency.
type RequestCodec interface {
	// EncodeBody returns the exact JSON body to POST for req. It reads
	// req.Command and req.Binding only; it never sees a credential.
	EncodeBody(req seam.DispatchRequest) ([]byte, error)
}

// StreamCodec decodes one response body — SSE framing when the request asked
// for stream=true, a single JSON object otherwise — into ordered
// seam.StreamEvent values delivered through sink. A 200 response can still carry an SSE error
// event, so terminal framing is this codec's responsibility, not an
// assumption Dispatch makes from the HTTP status alone. Implemented by the
// sibling leaf anthropic-sse (sse.go), whose StreamResult — including the
// turn's stop reason and accumulated tool calls — is the one StreamResult
// this package declares. (A join removed the second, narrower
// StreamResult this file used to declare: two leaves landed one type name
// each and the package did not compile.)
type StreamCodec interface {
	// Decode reads body until EOF, ctx is done, or a terminal event is
	// framed, emitting every event through sink in sequence order. It
	// returns the terminal facts the receipt needs. A cancelled ctx must
	// abort the read: body is the Body of an http.Response obtained from a
	// request built with http.NewRequestWithContext(ctx, ...), so the
	// standard library itself unblocks/errors any in-flight Read once ctx is
	// done — the codec does not need its own timer for that half.
	Decode(ctx context.Context, body io.Reader, streamID seam.OpaqueID, sink seam.StreamSink) (StreamResult, error)
}

// Adapter implements seam.ProviderAdapter (ports.go:21-38) for
// PMB-Q06-FIRST-ANTHROPIC-001 over RT-ANTHROPIC-SUBSCRIPTION-MESSAGES; see
// doc.go for the route's full contract summary. Every field is set once in
// NewAdapter and never mutated afterward, so Dispatch needs no lock: there is
// no owned mutable state to guard.
type Adapter struct {
	bindingID    seam.OpaqueID
	transport    *transport
	requestCodec RequestCodec
	streamCodec  StreamCodec
	log          *slog.Logger
}

// NewAdapter builds the adapter for bindingID. httpClient may be nil, which
// selects http.DefaultClient; log may be nil, which selects slog.Default().
func NewAdapter(bindingID seam.OpaqueID, httpClient *http.Client, requestCodec RequestCodec, streamCodec StreamCodec, log *slog.Logger) *Adapter {
	return NewAdapterAtBase(bindingID, httpClient, apiBaseURL, requestCodec, streamCodec, log)
}

// NewAdapterAtBase shares the Messages wire codec with the direct API route.
// Credential qualification remains route-specific at the HTTP handle, so a
// subscription handle cannot cross into this adapter by accident.
func NewAdapterAtBase(bindingID seam.OpaqueID, httpClient *http.Client, baseURL string, requestCodec RequestCodec, streamCodec StreamCodec, log *slog.Logger) *Adapter {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	if log == nil {
		log = slog.Default()
	}
	return &Adapter{
		bindingID:    bindingID,
		transport:    newTransport(httpClient, baseURL),
		requestCodec: requestCodec,
		streamCodec:  streamCodec,
		log:          log.With(seam.LogKeyModule, string(seam.ModuleProviderAnthropic)),
	}
}

// BindingID returns the exact binding this adapter serves.
func (a *Adapter) BindingID() seam.OpaqueID { return a.bindingID }

// SSE owns the exact assistant block sequence, including signed thinking.
// Presentation deltas must never be reconstructed into continuation history.
func (a *Adapter) OwnsAssistantContent() bool { return true }

// Dispatch performs one provider turn per ports.go:21-38. It never mints a
// conversation identity and never chooses a payer. A failure whose cause
// Anthropic documents is named on DispatchOutcome.Failure (adapter_failure.go,
// transport_failure.go); any other non-nil error is transport/adapter evidence
// that seam.OutcomeClassifier turns into a typed, presented outcome.
//
// Each HTTP attempt writes one event (unit_kind provider.anthropic.attempt,
// attempt.go): a replayed rejection is superseded, and the final attempt's
// event is written once its reply is settled.
func (a *Adapter) Dispatch(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
	var adjustments []seam.RequestAdjustment
	out, err := a.dispatch(ctx, req, sink, &adjustments)
	if len(adjustments) > 0 {
		out.RequestAdjustments = append(adjustments, out.RequestAdjustments...)
	}
	return out, err
}

// stopReasonFromWire maps Anthropic's stop_reason strings onto the
// provider-neutral seam enum (seam/tools.go: an adapter maps its own stop
// signal onto the enum and never invents a fifth value). stop_sequence ends
// the turn with no pending tools, which for the host's one decision — run
// tools or stop — is exactly end_turn. An empty stop reason stays empty: the
// stream ended without one, and pretending otherwise would hide it.
func stopReasonFromWire(s string) seam.StopReason {
	switch s {
	case "tool_use":
		return seam.StopReasonToolUse
	case "end_turn", "stop_sequence":
		return seam.StopReasonEndTurn
	case "max_tokens", contextWindowStopReason: // cut at the context window: never run its tools
		return seam.StopReasonMaxTokens
	case "refusal":
		// A safety-classifier stop is a provider-ended turn, not a completion.
		return seam.StopReasonError
	case "":
		return seam.StopReason("")
	default:
		// Unknown future stop reasons carry no pending tool calls, so the
		// host-safe mapping is end_turn; the raw value is already on the
		// terminal log line above.
		return seam.StopReasonEndTurn
	}
}

// seamToolCalls converts the SSE codec's accumulated calls to the canonical
// seam shape carried on DispatchOutcome.ToolCalls (seam/tools.go).
func seamToolCalls(calls []ToolCall) []seam.ToolCall {
	if len(calls) == 0 {
		return nil
	}
	out := make([]seam.ToolCall, 0, len(calls))
	for _, c := range calls {
		out = append(out, seam.ToolCall{
			ID:        seam.OpaqueID(c.ID),
			Name:      c.Name,
			Arguments: c.Arguments,
			Index:     c.Index,
		})
	}
	return out
}

// countToolBlocks reports how many tool_use blocks req's canonical input
// carries. It is a log-line count only; it never copies block content into a
// log record (Content.Data is provider-neutral structured payload and is
// never logged by default, per messages.go's ContentBlock doc comment).
func countToolBlocks(c seam.Content) int {
	n := 0
	for _, b := range c.Blocks {
		if b.Type == seam.ContentBlockToolUse {
			n++
		}
	}
	return n
}
