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
func (a *Adapter) Dispatch(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (out seam.DispatchOutcome, err error) {
	if req.Binding != a.binding || req.Command.ModelBindingID != a.binding.ModelBindingID || req.Command.ExecutionMode != seam.ExecutionModeOrdinary || sink == nil {
		return out, fail("dispatch_coordinate_mismatch")
	}
	log := a.dispatchLog(req)
	if err = a.qualifyCredential(req.Credential); err != nil {
		return a.preflightFailure(ctx, log, err)
	}
	// Encode once before any network read: a history the adapter cannot
	// send is refused without touching Ollama.
	plan := &requestPlan{temperature: decideTemperature(req, dispatchFacts{})}
	if _, _, err = a.encodeWithPlan(req, false, plan, nil); err != nil {
		return a.preflightFailure(ctx, log, err)
	}
	facts, err := a.qualifyDispatch(ctx, log, req.Credential)
	if err != nil {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		return a.preflightFailure(ctx, log, err)
	}
	plan.tools.decision = facts.tools
	plan.window = a.planContextWindow(ctx, log, req, facts)
	plan.temperature = decideTemperature(req, facts)
	if ctx.Err() != nil {
		return out, ctx.Err()
	}
	warnPreparationBudgetAboveWindowBasis(log, req, plan.window)
	if err = a.decideToolWindow(log, req, plan); err != nil {
		return a.preflightFailure(ctx, log, err)
	}
	var reasoning foreignReasoning
	body, requestObservation, err := a.encodeWithPlan(req, log.Enabled(ctx, slog.LevelDebug), plan, &reasoning)
	if err != nil {
		return a.preflightFailure(ctx, log, err)
	}
	httpReq, err := a.request(ctx, http.MethodPost, "/api/chat", body, req.Credential)
	if err != nil {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		return a.preflightFailure(ctx, log, err)
	}
	if req.UsageObserver != nil {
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
	log.DebugContext(ctx, "ollama standing instructions encoded", slog.Any("standing_instruction", standingInstructionLogValue{req: req, body: body}))
	if requestObservation != nil {
		requestObservation.log(log)
	}
	reasoning.logOmitted(log)
	log.Info("ollama request dispatch", dispatchAttrs(req, body, plan)...)
	resp, sendErr := a.client.Do(httpReq) // Exactly one reserved effect; never retry.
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
		failed, failure := a.sendFailure(log, out, sendErr)
		return failed, errors.Join(failure, observeErr)
	}
	defer resp.Body.Close()
	requestID := boundedHeader(resp.Header.Get("x-request-id"))
	out.Evidence = []seam.Evidence{{Source: "ollama.chat", ProviderRequestID: requestID, ProviderStatus: strconv.Itoa(resp.StatusCode), RetryAfterMS: retryafter.FromHeaders(resp.Header, time.Now()), RedactionStatus: "body_excluded"}}
	log.Info("ollama response received", "method", http.MethodPost, "endpoint", "/api/chat", "model", a.binding.VendorModelID, "status", resp.StatusCode, "request_id", requestID)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		out, err = a.httpFailure(ctx, log, req, sink, resp, out, plan)
	} else {
		out, err = a.finishDecode(ctx, log, req, sink, resp, out, plan)
	}
	out.HostToolsWithheld = a.withheldReport(plan)
	return out, err
}

// finishDecode reads Ollama's answer and records usage plus separately
// qualified planned and observed context-window evidence.
func (a *Adapter) finishDecode(ctx context.Context, log *slog.Logger, req seam.DispatchRequest, sink seam.StreamSink,
	resp *http.Response, out seam.DispatchOutcome, plan *requestPlan) (seam.DispatchOutcome, error) {
	var textTools *textToolFilter
	if plan.tools.emulated {
		textTools = newTextToolFilter(plan.tools.text)
	}
	decoded, facts, streamObservation, decodeErr := a.decode(ctx, resp.Body, req, sink, log.Enabled(ctx, slog.LevelDebug), textTools)
	decoded.Started, decoded.Evidence = out.Started, out.Evidence
	logTextTools(log, textTools)
	decoded = markContextWindowStop(log, req, decoded, facts)
	reported := len(facts) != 0
	facts = withContextWindow(facts, plan.window)
	observation := observeUsage(facts, out.Evidence[0].ProviderRequestID, decodeErr == nil, plan.window.evidence())
	if reported {
		decoded.Usage = &seam.Usage{Source: "ollama.chat", Confidence: "provider_reported", Facts: observation.RawFacts}
	}
	if req.UsageObserver != nil {
		decodeErr = errors.Join(decodeErr, recordUsage(ctx, req.UsageObserver, observation))
	}
	if decodeErr != nil && !errors.Is(decodeErr, context.Canceled) {
		decoded.AssistantContent = nil
		logResponseFailure(log, decodeErr)
	}
	if streamObservation != nil {
		streamObservation.log(log, decoded)
	}
	log.Info("ollama dispatch ended", "terminal", decoded.TerminalEventType, "stop_reason", decoded.StopReason, "tool_calls", len(decoded.ToolCalls), "failed", decodeErr != nil)
	var response *ResponseError
	if errors.As(decodeErr, &response) && response.Reason == contextLengthExceeded {
		return a.overflowOutcome(ctx, log, req, decoded, decodeErr, plan.window)
	}
	return decoded, decodeErr
}

func recordUsage(ctx context.Context, observer seam.UsageObserver, observation seam.UsageObservation) error {
	capture, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return observer.Observe(capture, observation)
}
