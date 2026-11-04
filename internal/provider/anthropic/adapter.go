package anthropic

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strconv"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RequestCodec builds the wire request body for one dispatch: model,
// max_tokens, messages, system blocks, tools, and stream, all as distinct
// fields (doc.go, provider-account-route-contract.v1.md). Implemented by the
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
// seam.StreamEvent values delivered through sink, per
// wire-contract.v1.md:82-89. A 200 response can still carry an SSE error
// event, so terminal framing is this codec's responsibility, not an
// assumption Dispatch makes from the HTTP status alone. Implemented by the
// sibling leaf anthropic-sse (sse.go), whose StreamResult — including the
// turn's stop reason and accumulated tool calls — is the one StreamResult
// this package declares. (The wave-4 join removed the second, narrower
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
func (a *Adapter) Dispatch(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
	var adjustments []seam.RequestAdjustment
	out, err := a.dispatch(ctx, req, sink, &adjustments)
	if len(adjustments) > 0 {
		out.RequestAdjustments = append(adjustments, out.RequestAdjustments...)
	}
	return out, err
}

func (a *Adapter) dispatch(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink, adjustments *[]seam.RequestAdjustment) (seam.DispatchOutcome, error) {
	log := a.log.With(
		seam.LogKeyOperationID, string(req.Command.OperationID),
		seam.LogKeyTraceID, string(req.Command.TraceID),
	)
	started := time.Now()

	// HTTPCredentialHandle, not the resolver's choice of lane: a route bound
	// to a process-environment credential is a wiring bug this adapter must
	// refuse rather than silently accept (ports.go:18-20, HTTPCredentialHandle
	// vs ProcessCredentialHandle split).
	cred, ok := req.Credential.(seam.HTTPCredentialHandle)
	if !ok {
		started := false
		log.Error("anthropic request preflight refused", "cause_type", "http_credential_required", "provider_effect", false, "effect", "request not sent; wiring defect")
		return seam.DispatchOutcome{Started: &started}, fmt.Errorf(
			"anthropic: credential handle does not support HTTP application (auth_class=%s)", req.Credential.AuthClass())
	}

	body, encoded, err := encodeBody(a.requestCodec, req)
	if err != nil {
		return preflightRefused(log, err)
	}
	*adjustments = encoded

	logRequestDispatch(log, req, body, encoded)

	// The transport applies the credential while building its HTTP request.
	// If that fails, BeforeEffect is never reached and no provider request can
	// have been sent. Preserve that fact for the host's terminal classifier.
	effectBoundaryReached := false
	beforeEffect := func(effectCtx context.Context) error {
		effectBoundaryReached = true
		if req.UsageObserver == nil {
			return nil
		}
		at := time.Now().UTC()
		if err := req.UsageObserver.BeforeEffect(effectCtx, seam.UsageEffect{ObservedAt: at}); err != nil {
			return err
		}
		if marker, ok := req.UsageObserver.(seam.UsageDispatchObserver); ok {
			return marker.DispatchStarted(effectCtx, time.Now().UTC())
		}
		return nil
	}
	sent := a.sendWithRecovery(ctx, log, req, cred, body, beforeEffect)
	*adjustments = append(*adjustments, recoveryAdjustments(body, sent.applied)...)
	if sent.err != nil {
		return a.sendFailed(ctx, log, sent, effectBoundaryReached)
	}
	if sent.resp == nil {
		return httpFailed(ctx, log, req, sent)
	}
	resp := sent.resp
	defer resp.Body.Close()
	mediaType, _, mediaErr := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if mediaErr != nil || len(mediaType) > 128 {
		mediaType = "unavailable"
	}
	log.Info("anthropic: response received", "receipt", true, "status", resp.StatusCode, "requested_stream", req.Command.Stream, "response_media_type", mediaType)

	requestID := resp.Header.Get("request-id")
	status := strconv.Itoa(resp.StatusCode)

	decodeCtx := ctx
	if req.UsageObserver != nil {
		decodeCtx = withUsageObserver(ctx, req.UsageObserver, requestID)
	}
	allowance := readAllowance(resp.Header)
	logAllowance(log, allowance, req.Binding.VendorModelID)
	decodeCtx = withAllowance(decodeCtx, allowance)
	decodeCtx = WithAssistantBinding(decodeCtx, req.Binding)
	decodeCtx = withAssistantRouteModel(decodeCtx, req.RouteModel)
	decodeCtx = withLogIdentity(decodeCtx, req.Command.OperationID, req.Command.TraceID)
	result, err := a.streamCodec.Decode(decodeCtx, resp.Body, req.StreamID, sink)
	if result.ThinkingDropped > 0 {
		*adjustments = append(*adjustments, seam.RequestAdjustment{Setting: "reasoning_replay", Decision: "dropped",
			Reason: "provider_dropped_replayed_thinking", Count: result.ThinkingDropped})
	}
	out := seam.DispatchOutcome{
		ProviderSession:  result.ProviderSession,
		AssistantContent: result.AssistantContent,
		Usage:            result.Usage,
		Evidence: []seam.Evidence{{
			Source:            "anthropic.messages",
			ProviderRequestID: requestID,
			ProviderStatus:    status,
			RedactionStatus:   "body_excluded",
		}},
		TerminalEventType: result.TerminalEventType,
		StopReason:        stopReasonFromWire(result.StopReason),
		ToolCalls:         seamToolCalls(result.ToolCalls),
	}
	var observeErr error
	if req.UsageObserver != nil {
		reason := "complete"
		if isExpectedStreamCancellation(decodeCtx, err) {
			reason = "cancelled"
		} else if err != nil {
			reason = "stream_error"
		}
		observation := usageObservation(result.Usage, result.ProviderSession, requestID, reason, time.Now())
		observation.Allowance = allowance
		observeErr = req.UsageObserver.Observe(context.WithoutCancel(ctx), observation)
	}
	if err != nil {
		return out, decodeFailed(log, decodeCtx, &out, err, observeErr, sent.wire, requestID, req.Purpose)
	}
	if observeErr != nil {
		return out, fmt.Errorf("anthropic: observe usage: %w", observeErr)
	}
	if result.StopReason != "" && stopReasonFromWire(result.StopReason) == seam.StopReasonEndTurn &&
		result.StopReason != "end_turn" && result.StopReason != "stop_sequence" {
		log.Warn("anthropic: unrecognized stop_reason treated as end_turn", "effect", "reply treated as a normal end of turn", "decision", "unrecognized_stop_reason_end_turn",
			"stop_reason", boundedToken(result.StopReason))
	}

	log.Info("anthropic: terminal",
		"terminal_event_type", string(result.TerminalEventType),
		"stop_reason", result.StopReason,
		"tool_calls", len(result.ToolCalls),
		"elapsed_ms", time.Since(started).Milliseconds(),
	)
	return markContextWindowStop(log, req, out, result.StopReason), nil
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
