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
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"time"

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
		return nil, errors.New("openaicompat: invalid settings: " + err.Error())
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

func (a *Adapter) Dispatch(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
	started := false
	out := seam.DispatchOutcome{Started: &started}
	if req.Binding != a.binding || req.Command.ModelBindingID != a.binding.ModelBindingID || sink == nil {
		return out, errors.New("openaicompat: dispatch coordinates do not match")
	}
	cred, ok := req.Credential.(seam.HTTPCredentialHandle)
	if !ok {
		return out, errors.New("openaicompat: HTTP credential required")
	}
	l := a.dispatchLog(req)
	logRoute(ctx, l, a)
	opts := requestOptions(ctx, l, a.settings.Dialect)
	opts.Log = a.log // the image record names its own operation, route and model
	body, err := openai.EncodeChatRequest(req, a.definitions, opts)
	if err != nil {
		var refusal *provider.RequestRefusal
		if errors.As(err, &refusal) {
			l.InfoContext(ctx, "openaicompat request refused before sending", "receipt", true, "cause", err.Error())
		} else {
			l.ErrorContext(ctx, "openaicompat request refused before sending", "cause", err.Error(), "effect", "request not sent; encoder defect")
		}
		return out, err
	}
	if err = checkTools(ctx, l, a, body); err != nil {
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
	if err = sink.Emit(openai.NewStreamEvent(req, 0, seam.StreamMessageStarted, nil, false)); err != nil {
		return out, err
	}
	began := time.Now()
	l.DebugContext(ctx, "openaicompat request sent", "stream", req.Command.Stream, "body_bytes", len(body))
	resp, err := a.client.Do(httpReq)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			l.InfoContext(ctx, "openaicompat transport cancelled", "receipt", true, "cause", "context_canceled", "elapsed_ms", time.Since(began).Milliseconds())
		} else {
			l.WarnContext(ctx, "openaicompat transport error", "cause", err.Error(), "elapsed_ms", time.Since(began).Milliseconds(), "effect", "turn failed; request may have reached the host")
		}
		if status := provider.TransportFailureStatus(err); status != "" {
			out.Evidence = []seam.Evidence{{Source: "openaicompat.transport", ProviderStatus: status, RedactionStatus: "body_excluded"}}
		}
		return out, err
	}
	defer resp.Body.Close()
	requestID := openai.BoundedRequestID(resp.Header.Get("x-request-id"))
	l.InfoContext(ctx, "openaicompat response received", "status", resp.StatusCode, "request_id", requestID, "elapsed_ms", time.Since(began).Milliseconds())
	out.Evidence = []seam.Evidence{{Source: source, ProviderRequestID: requestID, ProviderStatus: strconv.Itoa(resp.StatusCode),
		RetryAfterMS: retryafter.FromHeaders(resp.Header, time.Now()), RedactionStatus: "body_excluded"}}
	r := &run{a: a, l: l, req: req, sink: sink, requestID: requestID, began: began}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return r.httpFailure(ctx, resp, out)
	}
	var result seam.DispatchOutcome
	var dispatchErr error
	if req.Command.Stream {
		result, dispatchErr = r.stream(ctx, resp.Body, out)
	} else {
		result, dispatchErr = r.single(ctx, resp.Body, out)
	}
	accepted := dispatchErr == nil && result.TerminalEventType == seam.StreamMessageCompleted
	usageErr := openai.ObserveUsage(ctx, req.UsageObserver, result.Usage, requestID, accepted || r.usageFinal, "", source)
	finalErr := errors.Join(dispatchErr, usageErr)
	r.completed(ctx, result, finalErr)
	return result, finalErr
}

var _ seam.ProviderAdapter = (*Adapter)(nil)
