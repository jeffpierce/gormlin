// Package ollama implements ordinary Ollama local and direct-cloud HTTP turns.
package ollama

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/provider/retryafter"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const localRoute = "RT-OLLAMA-LOCAL-PROXY"
const cloudRoute = "RT-OLLAMA-SUBSCRIPTION-CLOUD-HTTP"
const relayRoute = "RT-OLLAMA-SUBSCRIPTION-LOCAL-RELAY"

type Adapter struct {
	binding     seam.BindingCoordinate
	base        string
	client      *http.Client
	definitions func() []seam.ToolDefinition
	log         *slog.Logger
	local       bool
	relay       bool
}

// NewAdapter performs no network or credential work. The caller owns transport
// isolation, redirect/proxy policy, and its exact route-generation lifetime.
func NewAdapter(binding seam.BindingCoordinate, baseURL string, client *http.Client, definitions func() []seam.ToolDefinition, log *slog.Logger) (*Adapter, error) {
	if binding.AccountID == "" || binding.RouteInstanceID == "" || binding.VendorModelID == "" || binding.ExecutionMode != seam.ExecutionModeOrdinary || client == nil {
		return nil, fail("invalid_adapter_configuration")
	}
	u, err := url.Parse(baseURL)
	if err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return nil, fail("invalid_endpoint")
	}
	local := false
	relay := false
	switch binding.RouteTypeID {
	case localRoute:
		local = true
		ip := net.ParseIP(u.Hostname())
		if (u.Scheme != "http" && u.Scheme != "https") || !(strings.EqualFold(u.Hostname(), "localhost") || (ip != nil && ip.IsLoopback())) {
			return nil, fail("local_endpoint_not_loopback")
		}
	case cloudRoute:
		if u.Scheme != "https" || u.Host != "ollama.com" {
			return nil, fail("cloud_endpoint_not_direct")
		}
	case relayRoute:
		relay = true
		ip := net.ParseIP(u.Hostname())
		if u.Scheme != "http" || !(strings.EqualFold(u.Hostname(), "localhost") || (ip != nil && ip.IsLoopback())) {
			return nil, fail("relay_endpoint_not_loopback_http")
		}
	default:
		return nil, fail("unsupported_route_type")
	}
	if log == nil {
		log = slog.Default()
	}
	return &Adapter{binding: binding, base: strings.TrimRight(baseURL, "/"), client: client, definitions: definitions, log: log.With("module", "provider.ollama"), local: local, relay: relay}, nil
}

func (a *Adapter) BindingID() seam.OpaqueID { return a.binding.ModelBindingID }

// Dispatch sends exactly one /api/chat request. Everything before the effect
// marker is a definite no-request refusal (preflightFailure); everything
// after it is Ollama's answer, a definite response failure, or uncertain.
// Its one event (unit_kind provider.ollama.attempt) is written once the reply
// is settled or the attempt ends, whatever path it takes.
func (a *Adapter) Dispatch(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (out seam.DispatchOutcome, err error) {
	ctx, unit := diag.StartUnit(ctx, a.log, diag.UnitSpec{Kind: UnitKindAttempt,
		OperationID: req.Command.OperationID, TraceID: req.Command.TraceID})
	// Ends the unit, or holds it for the retry owner's decision (EndAttempt).
	defer provider.EndAttempt(ctx, unit, req.Binding, &out, &err, nil)
	defer func() { noteUsageWriteFailure(unit, err) }()
	a.noteBinding(unit, req)
	provider.NoteHTTPAttempt(ctx, unit)
	out, err = a.dispatch(ctx, unit, req, sink)
	if out.Started == nil || !*out.Started {
		unit.SetEffect(seam.EffectNone) // nothing reached /api/chat
	}
	return out, err
}

func (a *Adapter) dispatch(ctx context.Context, unit *diag.Unit, req seam.DispatchRequest, sink seam.StreamSink) (out seam.DispatchOutcome, err error) {
	if req.Binding != a.binding || req.Command.ModelBindingID != a.binding.ModelBindingID || req.Command.ExecutionMode != seam.ExecutionModeOrdinary || sink == nil {
		return out, fail("dispatch_coordinate_mismatch")
	}
	log := a.dispatchLog(req) // DEBUG forensics and once-per-model warnings only
	if err = a.qualifyCredential(req.Credential); err != nil {
		return a.preflightFailure(ctx, err)
	}
	// Encode once before any network read: a history the adapter cannot
	// send is refused without touching Ollama.
	plan := &requestPlan{temperature: decideTemperature(req, dispatchFacts{})}
	if _, _, err = a.encodeWithPlan(req, false, plan, nil); err != nil {
		return a.preflightFailure(ctx, err)
	}
	stopPrepare := unit.Stage("prepare")
	facts, window, err := a.prepare(ctx, log, req)
	stopPrepare()
	if ctx.Err() != nil {
		return out, ctx.Err()
	}
	if err != nil {
		return a.preflightFailure(ctx, err)
	}
	plan.tools.decision, plan.window = facts.tools, window
	plan.temperature = decideTemperature(req, facts)
	if err = a.decideToolWindow(log, req, plan); err != nil {
		return a.preflightFailure(ctx, err)
	}
	var reasoning foreignReasoning
	body, requestObservation, err := a.encodeWithPlan(req, log.Enabled(ctx, slog.LevelDebug), plan, &reasoning)
	if err != nil {
		return a.preflightFailure(ctx, err)
	}
	httpReq, err := a.request(ctx, http.MethodPost, "/api/chat", body, req.Credential)
	if err != nil {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		return a.preflightFailure(ctx, err)
	}
	if req.UsageObserver != nil {
		plan.standing.RecordEncodedGuide(req.UsageObserver)
		if err = req.UsageObserver.BeforeEffect(ctx, seam.UsageEffect{ObservedAt: time.Now().UTC(), ObservedDestination: facts.destination}); err != nil {
			return out, err
		}
		if marker, ok := req.UsageObserver.(seam.UsageDispatchObserver); ok {
			if err = marker.DispatchStarted(ctx, time.Now().UTC()); err != nil {
				return out, err
			}
		}
	}
	started := true
	out.Started = &started
	plan.logStandingGuide(ctx, log, req)
	log.DebugContext(ctx, "ollama standing instructions encoded", slog.Any("standing_instruction", standingInstructionLogValue{req: req, body: body, window: plan.standing.WindowTokens}))
	if requestObservation != nil {
		requestObservation.log(log)
	}
	reasoning.note(unit)
	noteRequest(unit, req, body, plan)
	stopHeaders := unit.Stage("response_headers")
	resp, sendErr := a.client.Do(httpReq) // Exactly one reserved effect; never retry.
	stopHeaders()
	if sendErr != nil {
		var observeErr error
		if req.UsageObserver != nil {
			observation := observeUsage(withContextWindow(nil, plan.window), "", false, plan.window.evidence())
			observation.Reason = "transport_failure"
			observeErr = recordUsage(ctx, req.UsageObserver, observation)
		}
		if ctx.Err() != nil {
			return out, errors.Join(ctx.Err(), observeErr)
		}
		failed, failure := a.sendFailure(unit, out, sendErr)
		return failed, errors.Join(failure, observeErr)
	}
	defer resp.Body.Close()
	unit.SetEffect(seam.EffectObserved)
	requestID := boundedHeader(resp.Header.Get("x-request-id"))
	out.Evidence = []seam.Evidence{{Source: "ollama.chat", ProviderRequestID: requestID, ProviderStatus: strconv.Itoa(resp.StatusCode), RetryAfterMS: retryafter.FromHeaders(resp.Header, time.Now()), RedactionStatus: "body_excluded"}}
	unit.Set("status", resp.StatusCode)
	unit.Set("request_id", requestID)
	stopReply := unit.Stage("reply")
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		out, err = a.httpFailure(ctx, req, sink, resp, out, plan)
	} else {
		seam.ObserveProviderHandoff(ctx, req.UsageObserver) // only an accepted request hands the inbox input over
		out, err = a.finishDecode(ctx, log, req, sink, resp, out, plan)
	}
	stopReply()
	out.HostToolsWithheld = a.withheldReport(plan)
	return out, err
}

func recordUsage(ctx context.Context, observer seam.UsageObserver, observation seam.UsageObservation) error {
	capture, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := observer.Observe(capture, observation); err != nil {
		return &usageWriteError{err: err}
	}
	return nil
}
