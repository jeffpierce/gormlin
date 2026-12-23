package openai

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/provider/retryafter"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const RouteType = "RT-OPENAI-API-HTTP"
const SubscriptionRouteType = "RT-OPENAI-SUBSCRIPTION-RESPONSES"

type Adapter struct {
	binding     seam.BindingCoordinate
	base        string
	client      *http.Client
	definitions func() []seam.ToolDefinition
	log         *slog.Logger
}

type streamTool struct{ id, name, arguments string }

func NewAdapter(binding seam.BindingCoordinate, base string, client *http.Client, definitions func() []seam.ToolDefinition, log *slog.Logger) (*Adapter, error) {
	if binding.AccountID == "" || binding.RouteInstanceID == "" || binding.VendorModelID == "" || binding.ExecutionMode != seam.ExecutionModeOrdinary || binding.RouteTypeID != RouteType || client == nil {
		return nil, errors.New("openai: invalid adapter configuration")
	}
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || !strings.EqualFold(u.Host, "api.openai.com") || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/" && u.Path != "/v1") {
		return nil, errors.New("openai: invalid endpoint")
	}
	if log == nil {
		log = slog.Default()
	}
	base = strings.TrimSuffix(strings.TrimRight(base, "/"), "/v1")
	return &Adapter{binding: binding, base: base, client: client, definitions: definitions, log: log.With("module", "provider.openai")}, nil
}
func (a *Adapter) BindingID() seam.OpaqueID { return a.binding.ModelBindingID }

func (a *Adapter) Dispatch(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
	started := false
	out := seam.DispatchOutcome{Started: &started}
	if req.Binding != a.binding || req.Command.ModelBindingID != a.binding.ModelBindingID || sink == nil {
		return out, errors.New("openai: dispatch coordinates do not match")
	}
	cred, ok := req.Credential.(seam.HTTPCredentialHandle)
	if !ok {
		return out, errors.New("openai: HTTP credential required")
	}
	subscription := req.Binding.RouteTypeID == SubscriptionRouteType
	if subscription && (cred.AuthClass() != seam.AuthClassSubscriptionOAuth || cred.ReferenceID() == "" || cred.Generation() < 1) {
		return out, errors.New("openai: selected subscription OAuth credential required")
	}
	if subscription && req.Command.ConversationID == "" {
		err := refuse("conversation_id_missing") // no stable id for the session headers
		a.logPreflightRefusal(err)
		return out, err
	}
	responses := subscription || usesResponsesAPI(req.Binding.VendorModelID)
	body, replay, err := encodeRequest(req, a.definitions)
	if err != nil {
		a.logPreflightRefusal(err)
		return out, err
	}
	endpoint := "/v1/chat/completions"
	source := "openai.chat.completions"
	offer := imageGenerationOffer(req)
	if subscription {
		body, err = encodeSubscriptionResponsesRequest(body)
		endpoint = "/v1/responses"
		source = "openai.subscription.responses"
	} else if responses {
		body, err = encodeResponsesRequestWith(body, hostedImageTool(offer))
		endpoint = "/v1/responses"
		source = "openai.responses"
	}
	if err != nil {
		a.logPreflightRefusal(err)
		return out, err
	}
	if subscription {
		ctx = subscriptionToolContext(ctx, body)
	}
	obs := a.newObs(ctx, req, endpoint)
	obs.sink = newCountingSink(sink)
	sink = obs.sink
	ctx = withObs(ctx, obs)
	obs.begin(ctx, req, body, toolCountOf(body))
	obs.imageOffer(ctx, offer)
	obs.temperatureDecision(ctx, req.Temperature, req.ReasoningEffort)
	obs.preparedRequest(ctx, body)
	if subscription {
		obs.promptLayout(ctx, body)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, a.base+endpoint, bytes.NewReader(body))
	if err != nil {
		return out, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if subscription {
		setSessionHeaders(httpReq.Header, req.Command.ConversationID)
		obs.sessionHeaders = true
	}
	if err = cred.Apply(httpReq); err != nil {
		return out, err
	}
	if err = sink.Emit(event(req, 0, seam.StreamMessageStarted, nil, false)); err != nil {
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
	out.Started = &started
	// Only now does the request go out; any refusal above sent nothing.
	a.logReasoningOmissions(ctx, req, replay)
	a.logImageReplay(ctx, req, replay)
	logChatToolImages(ctx, a.log, req, replay.toolImages)
	resp, err := a.client.Do(httpReq)
	if err != nil {
		obs.warn(err)
		obs.ended(ctx, out, err)
		if status := provider.TransportFailureStatus(err); status != "" {
			out.Evidence = []seam.Evidence{{Source: "openai.transport", ProviderStatus: status, RedactionStatus: "body_excluded"}}
		}
		return out, err
	}
	defer resp.Body.Close()
	requestID := boundedRequestID(resp.Header.Get("x-request-id"))
	obs.received(ctx, resp, requestID)
	out.Evidence = []seam.Evidence{{Source: source, ProviderRequestID: requestID, ProviderStatus: strconv.Itoa(resp.StatusCode), RetryAfterMS: retryafter.FromHeaders(resp.Header, time.Now()), RedactionStatus: "body_excluded"}}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		failure := parseStreamFailure("openai.http", "http_error", raw)
		category, parameter := rejectionCategory(bytes.NewReader(raw))
		if reportedField(category) != "" {
			out.Evidence[0].ProviderErrorCode = category
		}
		level := rejectionLevel(resp.StatusCode)
		if category == contextLengthExceeded {
			level = slog.LevelInfo // classified as a context overflow (compact-and-retry)
		}
		vendorMessage := redactVendorMessage(failure.Message)
		replayedItem := namedReplayedItem(vendorMessage, replay.sentIDs)
		if replayedItem != "" {
			rememberRejectedItem(req.Binding.AccountID, replayedItem) // left out of every later request (reasoning_replay.go admit)
		}
		a.log.Log(ctx, level, "openai request rejected", "receipt", level == slog.LevelInfo, "cause", "provider_rejected_request", "effect", "reply_not_produced", "status", resp.StatusCode, "request_id", requestID,
			"model", req.Binding.VendorModelID, "route_instance_id", req.Binding.RouteInstanceID,
			"category", category, "parameter", parameter, "provider_error_type", failure.Type, "provider_error_code", failure.Code,
			"provider_message", vendorMessage, "replayed_item", replayedItem, "replayed_images", replay.images, "replayed_reasoning", replay.replayed)
		cause := failure.typedFor(req).UnderlyingCause
		cause.ProviderStatus = strconv.Itoa(resp.StatusCode)
		cause.ProviderRequestID = requestID
		emitErr := sink.Emit(failureEvent(req, 1, cause))
		if emitErr == nil {
			out.TerminalEventType = seam.StreamMessageFailed
		}
		httpErr := &HTTPError{Code: resp.StatusCode, ProviderCode: reportedField(category), Param: reportedField(parameter), Message: failure.Message, ReplayedImages: replay.images,
			VendorMessage: vendorMessage, ReplayedItem: replayedItem}
		if category == "rate_limit_exceeded" || category == "insufficient_quota" || category == contextLengthExceeded || subscription {
			typed := failure.typedFor(req)
			typed.UnderlyingCause.ProviderStatus = strconv.Itoa(resp.StatusCode)
			typed.UnderlyingCause.ProviderRequestID = requestID
			typed.UnderlyingCause.CauseChain = httpErr.DispatchCause().CauseChain
			if category == "insufficient_quota" {
				typed.Code = seam.CodeProviderRejected
			}
			out.Failure = &typed
		}
		rejectErr := errors.Join(httpErr, emitErr,
			observeUsageSource(ctx, req.UsageObserver, nil, requestID, false, "http_error", source))
		obs.ended(ctx, out, rejectErr)
		return out, rejectErr
	}
	// Only an accepted request hands the inbox input over; a rejected one
	// leaves it undelivered.
	seam.ObserveProviderHandoff(ctx, req.UsageObserver)
	var result seam.DispatchOutcome
	var dispatchErr error
	if responses {
		result, dispatchErr = a.responses(ctx, req, sink, resp.Body, out)
	} else if req.Command.Stream {
		result, dispatchErr = a.stream(ctx, req, sink, resp.Body, out)
	} else {
		result, dispatchErr = a.single(ctx, req, sink, resp.Body, out)
	}
	// Hosted images bill apart from the chat tokens: their counts ride the
	// same usage observation so the attempt's estimate prices them.
	result.Usage = obs.imageUsage(result.Usage)
	var usageErr error
	if obs.providerStopped != "" {
		// A provider stop is a real terminal, not a broken stream: the usage
		// OpenAI reported for it is whole.
		usageErr = observeUsageSource(ctx, req.UsageObserver, result.Usage, requestID, result.Usage != nil, "provider_stopped", source)
	} else {
		// Completed turns, and failed Responses turns whose final usage OpenAI
		// still reported (responses_usage.go).
		usageErr = observeDispatchUsage(ctx, req.UsageObserver, result, requestID, dispatchErr, source)
	}
	finalErr := errors.Join(dispatchErr, usageErr)
	obs.streamSummary(ctx, finalErr)
	obs.ended(ctx, result, finalErr)
	return result, finalErr
}

var _ seam.ProviderAdapter = (*Adapter)(nil)
