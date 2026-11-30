// Package gemini implements the ordinary Gemini Generate Content HTTP route.
package gemini

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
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

const (
	RouteType        = "RT-GEMINI-API-GENERATE-CONTENT"
	defaultBase      = "https://generativelanguage.googleapis.com"
	maxResponseBytes = 64 << 20
	maxRecordBytes   = 8 << 20
	// maxMediaRecordBytes bounds one response record that may carry a
	// generated image's base64 and the largest image-part signature we retain.
	maxMediaRecordBytes = seam.MaxProviderPartSignatureBytes
)

type Adapter struct {
	binding     seam.BindingCoordinate
	base        string
	client      *http.Client
	definitions func() []seam.ToolDefinition
	log         *slog.Logger
}

func NewAdapter(binding seam.BindingCoordinate, baseURL string, client *http.Client, definitions func() []seam.ToolDefinition, log *slog.Logger) (*Adapter, error) {
	if binding.AccountID == "" || binding.RouteInstanceID == "" || binding.VendorModelID == "" || binding.ExecutionMode != seam.ExecutionModeOrdinary || binding.RouteTypeID != RouteType || client == nil {
		return nil, fail("invalid_adapter_configuration")
	}
	u, err := url.Parse(baseURL)
	if err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") || !strings.EqualFold(u.Scheme, "https") || !strings.EqualFold(u.Host, "generativelanguage.googleapis.com") {
		return nil, fail("invalid_endpoint")
	}
	if log == nil {
		log = slog.Default()
	}
	return &Adapter{binding: binding, base: strings.TrimRight(baseURL, "/"), client: client, definitions: definitions, log: log.With("module", string(seam.ModuleProviderGemini))}, nil
}

func (a *Adapter) BindingID() seam.OpaqueID { return a.binding.ModelBindingID }

// SupportsImageInput: Gemini chat models take images (and PDF and audio) as
// inlineData. The host hydrates object references on the dispatch copy and the
// request builder encodes them. The limits that remain: the shared hydrator
// refuses a dispatch whose conversation holds more than 32 attachments or
// 32 MiB of them (ERR-IMAGE-OBJECT-UNAVAILABLE, owned in internal/message);
// this adapter's 64 MiB encoded-request bound covers that cap plus text, so it
// refuses (request_size_exceeded) only for text beyond about 21 MiB. A history
// attachment Gemini cannot take becomes a text placeholder, never a refusal.
func (*Adapter) SupportsImageInput() bool { return true }

// SupportsPDFInput: a PDF attachment goes out as application/pdf inlineData
// (request_media.go inlineTypes, 50 MB inline limit).
func (*Adapter) SupportsPDFInput() bool { return true }

// DeliversAssistantImagesFor: model-role media are replayed as the shared
// text note (request_parts.go), so the host never reads them for this route,
// except this binding's own signed generated images, decided per block by
// DeliversAssistantImage (request_model_images.go).
func (*Adapter) DeliversAssistantImagesFor(seam.DispatchRequest) bool { return false }

func (a *Adapter) Dispatch(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
	started := false
	out := seam.DispatchOutcome{Started: &started}
	obs := a.newObs(ctx, req)
	refused := func(err error) (seam.DispatchOutcome, error) {
		obs.preflightRefused(ctx, err)
		return out, err
	}
	if req.Binding != a.binding || req.Command.ModelBindingID != a.binding.ModelBindingID || req.Command.ExecutionMode != seam.ExecutionModeOrdinary || sink == nil {
		return refused(refuseDetail("dispatch_coordinate_mismatch", "request binding differs from the adapter binding"))
	}
	cred, ok := req.Credential.(seam.HTTPCredentialHandle)
	if !ok || cred == nil {
		return refused(refuse("http_credential_required"))
	}
	pathModel := strings.TrimPrefix(a.binding.VendorModelID, "models/")
	if pathModel == "" || strings.Contains(pathModel, "/") || strings.Contains(pathModel, "\\") {
		return refused(refuseDetail("invalid_model_id", "model id is empty or contains a path separator"))
	}
	body, plan, err := buildRequest(req, a.definitions)
	if err != nil {
		return refused(err)
	}
	path := "/v1beta/models/" + url.PathEscape(pathModel) + ":generateContent"
	source := "gemini.generateContent"
	if req.Command.Stream {
		path = "/v1beta/models/" + url.PathEscape(pathModel) + ":streamGenerateContent?alt=sse"
		source = "gemini.streamGenerateContent"
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, a.base+path, strings.NewReader(string(body)))
	if err != nil {
		return refused(refuseDetail("request_build_failed", "HTTP request construction failed"))
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if err := cred.Apply(httpReq); err != nil {
		return refused(refuse("credential_apply_failed"))
	}
	if req.UsageObserver != nil {
		if err := req.UsageObserver.BeforeEffect(ctx, seam.UsageEffect{ObservedAt: time.Now().UTC()}); err != nil {
			return out, err
		}
		if marker, ok := req.UsageObserver.(seam.UsageDispatchObserver); ok {
			if err := marker.DispatchStarted(ctx, time.Now().UTC()); err != nil {
				return out, err
			}
		}
	}
	obs.planned(ctx, req, plan, req.Command.Stream, len(body))
	started = true
	resp, err := a.client.Do(httpReq)
	if err != nil {
		sendErr := fail("transport_send_failed")
		if ctx.Err() != nil {
			sendErr = ctx.Err()
		} else {
			obs.transportFailed(ctx, err)
			if status := provider.TransportFailureStatus(err); status != "" {
				out.Evidence = []seam.Evidence{{Source: "gemini.transport", ProviderStatus: status, RedactionStatus: "body_excluded"}}
			}
		}
		obs.ended(ctx, out, streamTally{}, sendErr)
		return out, sendErr
	}
	defer resp.Body.Close()
	seam.ObserveProviderHandoff(ctx, req.UsageObserver)
	requestID := boundedHeader(resp.Header.Get("x-request-id"))
	obs.received(ctx, resp.StatusCode, requestID)
	out.Evidence = []seam.Evidence{{Source: source, ProviderRequestID: requestID, ProviderStatus: strconv.Itoa(resp.StatusCode), RetryAfterMS: retryafter.FromHeaders(resp.Header, time.Now()), RedactionStatus: "body_excluded"}}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return a.rejected(ctx, req, sink, resp, out, requestID, obs)
	}
	d := newDecoder(req, sink, a.binding, requestID)
	d.onPartRefused = func(refusal *protocolError) { obs.partRefused(ctx, refusal) }
	decodeErr := d.run(ctx, resp.Body)
	decoded := d.out
	decoded.Started, decoded.Evidence = out.Started, out.Evidence
	if d.lastID != "" {
		// Generate Content is stateless: responseId is evidence, never a session.
		decoded.Evidence[0].ProviderRequestID = d.lastID
	}
	usage := usageObservation(d.facts, decoded.Evidence[0].ProviderRequestID, decodeErr == nil)
	usage.ObservedServiceTier = d.serviceTier
	if len(d.facts) != 0 {
		decoded.Usage = &seam.Usage{Source: "gemini.generateContent", Confidence: "provider_reported", Facts: usage.RawFacts, ObservedServiceTier: d.serviceTier}
	}
	obsErr := observe(ctx, req.UsageObserver, &usage, decoded.Evidence[0].ProviderRequestID, usage.Reason)
	finalErr := errors.Join(decodeErr, obsErr)
	obs.ended(ctx, decoded, d.tally, finalErr)
	return decoded, finalErr
}

// rejected keeps Google's error envelope: the typed failure names the cause,
// Google's retry delay paces this route, and the log line carries the rest.
func (a *Adapter) rejected(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink, resp *http.Response, out seam.DispatchOutcome, requestID string, obs *dispatchObs) (seam.DispatchOutcome, error) {
	// One bounded read serves both the named rejection and the shared
	// context-overflow classification (compact-and-retry).
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, providerErrorLimit+1))
	httpErr := readHTTPError(resp.StatusCode, bytes.NewReader(raw))
	overflow, overflowed := readContextOverflow(bytes.NewReader(raw), resp.StatusCode)
	obs.rejected(ctx, httpErr, requestID, overflowed)
	if httpErr.RetryDelayMS != nil && (out.Evidence[0].RetryAfterMS == nil || *httpErr.RetryDelayMS > *out.Evidence[0].RetryAfterMS) {
		delay := *httpErr.RetryDelayMS
		out.Evidence[0].RetryAfterMS = &delay
	}
	if httpErr.Reason != "" {
		out.Evidence[0].ProviderErrorCode = httpErr.Reason
	} else if httpErr.GoogleStatus != "" {
		out.Evidence[0].ProviderErrorCode = httpErr.GoogleStatus
	}
	typed := rejectionFailure(httpErr, strings.TrimPrefix(a.binding.VendorModelID, "models/"), requestID)
	failed := newDecoder(req, sink, a.binding, requestID)
	emitErr := failed.emit(seam.StreamMessageStarted, nil, nil, nil)
	if emitErr == nil {
		if emitErr = failed.emit(seam.StreamMessageFailed, nil, nil, &typed.UnderlyingCause); emitErr == nil {
			out.TerminalEventType = seam.StreamMessageFailed
		}
	}
	out.StopReason = seam.StopReasonError
	out.Failure = &typed
	obsErr := observe(ctx, req.UsageObserver, nil, requestID, "http_error")
	finalErr := errors.Join(httpErr, emitErr, obsErr)
	if overflowed {
		out, finalErr = a.overflowOutcome(req, out, overflow, finalErr)
	}
	obs.ended(ctx, out, streamTally{}, finalErr)
	return out, finalErr
}

func observe(ctx context.Context, observer seam.UsageObserver, observation *seam.UsageObservation, requestID, reason string) error {
	if observer == nil {
		return nil
	}
	if observation == nil {
		value := usageObservation(nil, requestID, false)
		observation = &value
	}
	if reason != "" {
		observation.Reason = reason
	}
	return observer.Observe(context.WithoutCancel(ctx), *observation)
}

func boundedHeader(value string) string {
	value = strings.TrimSpace(value)
	if len(value) > 512 {
		return ""
	}
	return value
}

func fail(reason string) error { return fmt.Errorf("gemini: %s", reason) }

func digestModel(raw modelWire) string {
	b, _ := json.Marshal(raw)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func scanLines(ctx context.Context, body io.Reader, fn func([]byte) error) error {
	limited := &io.LimitedReader{R: body, N: maxResponseBytes + 1}
	s := bufio.NewScanner(limited)
	s.Buffer(make([]byte, 64<<10), maxMediaRecordBytes)
	for s.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		if limited.N <= 0 {
			return fail("stream_size_exceeded")
		}
		if err := fn([]byte(s.Text())); err != nil {
			return err
		}
	}
	if err := s.Err(); err != nil {
		return fail("stream_read_failed")
	}
	return nil
}
