// Package openaicompat is the Chat Completions adapter for RT-OPENAI-COMPAT-HTTP:
// OpenAI-format hosts such as OpenRouter, Fireworks and custom hosts. It shares
// request encoding, usage and failure parsing with internal/provider/openai and
// adds the dialect handling, stream repairs and typed host errors those hosts
// need. An unknown dialect field never gates or drops anything: the plain
// OpenAI chat shape is sent and the log says "assumed".
package openaicompat

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/provider/openai"
	"github.com/jeffpierce/gormlin/internal/provider/retryafter"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	module = "provider.openaicompat"
	source = "openaicompat.chat.completions"
)

type Adapter struct {
	binding     seam.BindingCoordinate
	settings    providerconfig.CompatSettings
	endpoint    string
	host        string
	client      *http.Client
	definitions func() []seam.ToolDefinition
	log         *slog.Logger
}

func NewAdapter(binding seam.BindingCoordinate, settings providerconfig.CompatSettings, client *http.Client, definitions func() []seam.ToolDefinition, log *slog.Logger) (*Adapter, error) {
	if binding.AccountID == "" || binding.RouteInstanceID == "" || binding.VendorModelID == "" ||
		binding.ExecutionMode != seam.ExecutionModeOrdinary || binding.RouteTypeID != providerconfig.RouteTypeOpenAICompatHTTP || client == nil {
		return nil, errors.New("openaicompat: invalid adapter configuration")
	}
	settings.Dialect = settings.Dialect.Normalize()
	if err := settings.Validate(); err != nil {
		return nil, fmt.Errorf("openaicompat: invalid settings: %w", err)
	}
	u, err := url.Parse(settings.BaseURL)
	if err != nil {
		return nil, errors.New("openaicompat: invalid base url")
	}
	if log == nil {
		log = slog.Default()
	}
	return &Adapter{binding: binding, settings: settings, endpoint: settings.BaseURL + "/chat/completions", host: u.Host,
		client: client, definitions: definitions, log: log.With("module", module)}, nil
}

func (a *Adapter) BindingID() seam.OpaqueID { return a.binding.ModelBindingID }

// name is the operator-facing host name used in messages.
func (a *Adapter) name() string {
	if a.settings.DisplayName != "" {
		return a.settings.DisplayName
	}
	return a.host
}

// UnitKindAttempt is the unit_kind of one Chat Completions POST: the request,
// the host's answer, and the decoded reply, settled after the stream ends.
const UnitKindAttempt = "provider.openaicompat.attempt"

// Dispatch sends one Chat Completions request. Its one canonical event
// (unit.end, unit_kind provider.openaicompat.attempt) is written when the
// reply is settled or the attempt fails, whatever path it takes.
func (a *Adapter) Dispatch(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (out seam.DispatchOutcome, err error) {
	ctx, unit := diag.StartUnit(ctx, a.log, diag.UnitSpec{Kind: UnitKindAttempt,
		OperationID: req.Command.OperationID, TraceID: req.Command.TraceID})
	// Ends the unit, or holds it for the retry owner's decision (EndAttempt).
	defer provider.EndAttempt(ctx, unit, req.Binding, &out, &err, nil)
	unit.Set("account_id", string(a.binding.AccountID))
	unit.Set("route_instance_id", string(a.binding.RouteInstanceID))
	unit.Set("route_generation", a.binding.RouteGeneration)
	unit.Set("route_type_id", string(a.binding.RouteTypeID))
	unit.Set("model", a.binding.VendorModelID)
	provider.NoteHTTPAttempt(ctx, unit)
	out, err = a.dispatch(ctx, unit, req, sink)
	if out.Started != nil && !*out.Started {
		unit.SetEffect(seam.EffectNone) // nothing reached the host
	}
	return out, err
}

func (a *Adapter) dispatch(ctx context.Context, unit *diag.Unit, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
	started := false
	out := seam.DispatchOutcome{Started: &started}
	if req.Binding != a.binding || req.Command.ModelBindingID != a.binding.ModelBindingID || sink == nil {
		return out, errors.New("openaicompat: dispatch coordinates do not match")
	}
	cred, ok := req.Credential.(seam.HTTPCredentialHandle)
	if !ok {
		return out, errors.New("openaicompat: HTTP credential required")
	}
	noteRoute(unit, a)
	opts := requestOptions(unit, a.settings.Dialect)
	opts.Log = a.log // the image record names its own operation, route and model
	stopEncode := unit.Stage("encode")
	body, err := openai.EncodeChatRequest(req, a.definitions, opts)
	stopEncode()
	if err != nil {
		var refusal *provider.RequestRefusal
		if errors.As(err, &refusal) {
			unit.SetOutcome(seam.UnitOutcomeRefused)
		} // an unnamed encoder error is a defect: the event records it as failed
		return out, err
	}
	if err = checkTools(unit, a, body); err != nil {
		// The host cannot call tools: only a change of host or model fixes it.
		unit.SetOutcome(seam.UnitOutcomeRefused)
		unit.MarkOperatorActionable()
		return out, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, a.endpoint, bytes.NewReader(body))
	if err != nil {
		return out, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if err = cred.Apply(httpReq); err != nil {
		return out, err
	}
	if err = sink.Emit(openai.NewStreamEvent(req, 0, seam.StreamMessageStarted, nil, false)); err != nil {
		presendSinkFailed(unit, err)
		return out, err
	}
	if req.UsageObserver != nil {
		if err = req.UsageObserver.BeforeEffect(ctx, seam.UsageEffect{ObservedAt: time.Now().UTC()}); err != nil {
			return out, err
		}
		if marker, ok := req.UsageObserver.(seam.UsageDispatchObserver); ok {
			if err = marker.DispatchStarted(ctx, time.Now().UTC()); err != nil {
				return out, err
			}
		}
	}
	started = true
	began := time.Now()
	unit.Set("stream", req.Command.Stream)
	unit.Set("body_bytes", len(body))
	stopResponse := unit.Stage("response_headers")
	resp, err := a.client.Do(httpReq)
	stopResponse()
	if err != nil {
		// The request may have reached the host; the event leaves the effect unknown.
		if status := provider.TransportFailureStatus(err); status != "" {
			unit.Set("transport_status", status)
			out.Evidence = []seam.Evidence{{Source: "openaicompat.transport", ProviderStatus: status, RedactionStatus: "body_excluded"}}
		}
		return out, err
	}
	defer resp.Body.Close()
	unit.SetEffect(seam.EffectObserved) // the host read the request and answered
	requestID := openai.BoundedRequestID(resp.Header.Get("x-request-id"))
	unit.Set("status", resp.StatusCode)
	unit.Set("request_id", requestID)
	out.Evidence = []seam.Evidence{{Source: source, ProviderRequestID: requestID, ProviderStatus: strconv.Itoa(resp.StatusCode),
		RetryAfterMS: retryafter.FromHeaders(resp.Header, time.Now()), RedactionStatus: "body_excluded"}}
	r := &run{a: a, u: unit, req: req, sink: sink, requestID: requestID, began: began}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return r.httpFailure(ctx, resp, out)
	}
	seam.ObserveProviderHandoff(ctx, req.UsageObserver) // only an accepted request hands the inbox input over
	var result seam.DispatchOutcome
	var dispatchErr error
	stopReply := unit.Stage("reply")
	if req.Command.Stream {
		result, dispatchErr = r.stream(ctx, resp.Body, out)
	} else {
		result, dispatchErr = r.single(ctx, resp.Body, out)
	}
	stopReply()
	accepted := dispatchErr == nil && result.TerminalEventType == seam.StreamMessageCompleted
	usageErr := openai.ObserveUsage(ctx, req.UsageObserver, result.Usage, requestID, accepted || r.usageFinal, "", source)
	finalErr := errors.Join(dispatchErr, usageErr)
	r.completed(result, dispatchErr, usageErr)
	return result, finalErr
}

// presendSinkFailed names a stream sink that refused message.started before
// the request was written: nothing reached the host, which an HTTP rejection
// (the host read the request and answered) never is.
func presendSinkFailed(unit *diag.Unit, err error) {
	unit.SetOutcome(seam.UnitOutcomeFailed)
	unit.SetEffect(seam.EffectNone)
	unit.Set("request_sent", false)
	unit.SetCause(seam.Cause{Source: "provider.openaicompat", Type: "stream_sink_failed", Phase: seam.PhaseStream,
		Detail: "The stream sink refused message.started before the request was sent; nothing reached the host.",
		Chain:  []string{err.Error()}})
}

var _ seam.ProviderAdapter = (*Adapter)(nil)
