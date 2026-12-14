package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	responses := usesResponsesAPI(req.Binding.VendorModelID)
	body, replay, err := encodeRequest(req, a.definitions)
	if err != nil {
		a.logPreflightRefusal(err)
		return out, err
	}
	endpoint := "/v1/chat/completions"
	source := "openai.chat.completions"
	offer := imageGenerationOffer(req)
	if responses {
		body, err = encodeResponsesRequestWith(body, hostedImageTool(offer))
		if err != nil {
			a.logPreflightRefusal(err)
			return out, err
		}
		endpoint = "/v1/responses"
		source = "openai.responses"
	}
	obs := a.newObs(ctx, req, endpoint)
	obs.sink = newCountingSink(sink)
	sink = obs.sink
	ctx = withObs(ctx, obs)
	obs.begin(ctx, req, body, toolCountOf(body))
	obs.imageOffer(ctx, offer)
	obs.temperatureDecision(ctx, req.Temperature, req.ReasoningEffort)
	obs.preparedRequest(ctx, body)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, a.base+endpoint, bytes.NewReader(body))
	if err != nil {
		return out, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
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
		if category == "rate_limit_exceeded" || category == "insufficient_quota" || category == contextLengthExceeded {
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

func (a *Adapter) single(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink, body io.Reader, out seam.DispatchOutcome) (seam.DispatchOutcome, error) {
	var response struct {
		Error   json.RawMessage `json:"error"`
		Choices []struct {
			Message struct {
				Content   string `json:"content"`
				Refusal   string `json:"refusal"`
				ToolCalls []struct {
					ID       string `json:"id"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
			Finish string `json:"finish_reason"`
		} `json:"choices"`
		Usage       *usageWire `json:"usage"`
		ServiceTier string     `json:"service_tier"`
	}
	if err := decodeBounded(body, &response); err != nil {
		_ = sink.Emit(event(req, 1, seam.StreamMessageFailed, nil, true))
		return out, fmt.Errorf("openai: invalid completion response: %w", err)
	}
	usage, err := usageView(response.Usage)
	if err != nil {
		_ = sink.Emit(event(req, 1, seam.StreamMessageFailed, nil, true))
		return out, err
	}
	out.Usage = withObservedServiceTier(usage, "openai.chat.completions", response.ServiceTier)
	if obs := obsFrom(ctx); obs != nil {
		obs.chatUsageFinal = response.Usage != nil
	}
	if len(response.Error) > 0 && string(response.Error) != "null" {
		raw, _ := json.Marshal(response.Error)
		return failStream(req, sink, 1, parseStreamFailure("openai.chat.completions", "error", raw), out)
	}
	if len(response.Choices) == 0 {
		return failStream(req, sink, 1, parseStreamFailure("openai.chat.completions", "unparsed_error_event", nil), out)
	}
	choice := response.Choices[0]
	seq := int64(1)
	var blocks []seam.ContentBlock
	if reply := choice.Message.Content + choice.Message.Refusal; reply != "" {
		seq++
		text := seam.TextContent(reply)
		if err := sink.Emit(event(req, seq-1, seam.StreamContentDelta, &text, false)); err != nil {
			return out, err
		}
		blocks = append(blocks, text.Blocks...)
	}
	if reason := chatStopReason(choice.Finish, choice.Message.Refusal != ""); reason != "" {
		return stopTurn(ctx, req, sink, seq, providerStop{source: "openai.chat.completions", reason: reason,
			visibleBytes: len(choice.Message.Content + choice.Message.Refusal), droppedToolCalls: len(choice.Message.ToolCalls), textMatched: true}, out)
	}
	for index, call := range choice.Message.ToolCalls {
		if call.ID == "" || call.Function.Name == "" || !jsonObject([]byte(call.Function.Arguments)) {
			_ = sink.Emit(event(req, seq, seam.StreamMessageFailed, nil, true))
			return out, errors.New("openai: invalid tool call response")
		}
		id, source := seam.ToolCallIdentity(call.ID)
		out.ToolCalls = append(out.ToolCalls, seam.ToolCall{ID: id, IDSource: source, Name: call.Function.Name, Arguments: json.RawMessage(call.Function.Arguments), Index: index})
	}
	if len(out.ToolCalls) > 0 {
		for _, call := range out.ToolCalls {
			block := seam.ContentBlock{Type: seam.ContentBlockToolUse, ToolCall: &call}
			blocks = append(blocks, block)
			content := seam.Content{Blocks: []seam.ContentBlock{block}}
			if err := sink.Emit(event(req, seq, seam.StreamToolStarted, &content, false)); err != nil {
				return out, err
			}
			seq++
		}
	}
	if len(blocks) > 0 {
		out.AssistantContent = &seam.Content{Blocks: blocks}
	}
	terminal := event(req, seq, seam.StreamMessageCompleted, nil, true)
	if len(out.ToolCalls) > 0 || choice.Finish == "tool_calls" {
		out.StopReason = seam.StopReasonToolUse
	} else if choice.Finish == "length" {
		out.StopReason = seam.StopReasonMaxTokens
	} else {
		out.StopReason = seam.StopReasonEndTurn
	}
	out.TerminalEventType = seam.StreamMessageCompleted
	if err := sink.Emit(terminal); err != nil {
		return out, err
	}
	return out, nil
}

var _ seam.ProviderAdapter = (*Adapter)(nil)
