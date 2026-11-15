package openaicompat

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/provider/openai"
	"github.com/jeffpierce/gormlin/internal/provider/retryafter"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// run is the state of one dispatch after the request went out.
type run struct {
	a         *Adapter
	l         *slog.Logger
	req       seam.DispatchRequest
	sink      seam.StreamSink
	requestID string
	began     time.Time
	// observed facts for the completion receipt
	served, finish, usageSource string
	usageFinal                  bool
	reasoningBytes              int
	n                           int64
}

// errInfo is a host error object. Hosts disagree on whether code is a number
// (OpenRouter's HTTP-style code) or a token, so both are read.
type errInfo struct {
	Status                     int
	Code, Type, Param, Message string
}

// readError reads a whole error body ({"error":{...}}).
func readError(raw []byte) errInfo {
	var wire struct {
		Error   json.RawMessage `json:"error"`
		Message string          `json:"message"`
	}
	if json.Unmarshal(raw, &wire) != nil {
		return errInfo{Type: "unparsed_error"}
	}
	info := readErrorObject(wire.Error)
	if info.Message == "" {
		info.Message = openai.BoundedMessage(wire.Message)
	}
	return info
}

// readErrorObject reads the value of an "error" key: an object, or a bare string.
func readErrorObject(raw json.RawMessage) errInfo {
	info := errInfo{Type: "unparsed_error"}
	var bare string
	if json.Unmarshal(raw, &bare) == nil {
		info.Message = openai.BoundedMessage(bare)
		return info
	}
	var obj struct {
		Code    json.RawMessage `json:"code"`
		Type    string          `json:"type"`
		Param   string          `json:"param"`
		Message string          `json:"message"`
	}
	if json.Unmarshal(raw, &obj) != nil {
		return info
	}
	var number int
	var text string
	if json.Unmarshal(obj.Code, &number) == nil {
		info.Status = number
		info.Code = strconv.Itoa(number)
	} else if json.Unmarshal(obj.Code, &text) == nil {
		info.Code = openai.BoundedCode(text)
		if n, err := strconv.Atoi(text); err == nil {
			info.Status = n
		}
	}
	if t := openai.BoundedCode(obj.Type); t != "" {
		info.Type = t
	} else if info.Code != "" {
		info.Type = info.Code
	}
	info.Param = openai.BoundedCode(obj.Param)
	info.Message = openai.BoundedMessage(obj.Message)
	return info
}

func firstText(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// typedFor classifies a host error by its HTTP-style status (the real HTTP
// status, or the status inside a mid-stream error object).
func (r *run) typedFor(status int, info errInfo, retryAfter *int64) seam.TypedError {
	host := r.a.name()
	cause := seam.UnderlyingCause{Source: "openaicompat.http", Type: info.Type, Message: info.Message,
		ProviderRequestID: r.requestID, RetryAfterMS: retryAfter}
	if status != 0 {
		cause.ProviderStatus = strconv.Itoa(status)
	}
	typed := seam.TypedError{Phase: seam.PhaseProvider, Fallback: seam.FallbackNever, Resumption: seam.ResumptionManual}
	switch {
	case status == http.StatusTooManyRequests:
		typed.Code, typed.Retryability, typed.Presentation = seam.CodeRateLimited, seam.RetrySafeAfterBackoff, seam.PresentationTransient
		typed.Message = host + " is rate limiting this account or model (HTTP 429)."
		cause.Type = "rate_limited"
	case status == http.StatusPaymentRequired:
		typed.Code, typed.Retryability, typed.Presentation = seam.CodeProviderRejected, seam.RetryNever, seam.PresentationOperatorAttention
		typed.Message = host + " reports insufficient credits for this account (HTTP 402). Add credits at " + host + ", then send again."
		cause.Type = "insufficient_credits"
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		typed.Code, typed.Retryability, typed.Presentation = seam.CodeAuthRejected, seam.RetryExplicitPolicyOnly, seam.PresentationOperatorAttention
		typed.Message = host + " rejected the credential (HTTP " + strconv.Itoa(status) + "). Check the API key for this account."
		cause.Type = "auth_rejected"
	case status == http.StatusBadRequest && info.Param != "":
		typed.Code, typed.Retryability, typed.Presentation = seam.CodeProviderRejected, seam.RetryNever, seam.PresentationUserAction
		typed.Message = host + " rejected the request parameter " + info.Param + " (HTTP 400)."
		cause.Reason = "rejected_parameter:" + info.Param
	default:
		typed.Code, typed.Retryability, typed.Presentation = seam.CodeProviderRejected, seam.RetryCauseDependent, seam.PresentationTransient
		typed.Message = host + " ended the reply with an error."
		if status != 0 {
			typed.Message = host + " rejected the request (HTTP " + strconv.Itoa(status) + ")."
		}
		if info.Code != "" {
			typed.Message = strings.TrimSuffix(typed.Message, ".") + " (" + info.Code + ")."
		}
	}
	typed.UnderlyingCause = cause
	return typed
}

// fail emits the failed terminal for a typed error found in the stream or body.
func (r *run) fail(ctx context.Context, status int, info errInfo, out seam.DispatchOutcome, retryAfter *int64) (seam.DispatchOutcome, error) {
	typed := r.typedFor(status, info, retryAfter)
	r.l.Log(ctx, hostErrorLevel(status), "openaicompat host error", "receipt", hostErrorLevel(status) == slog.LevelInfo, "cause", "provider_rejected_request", "effect", "reply_not_produced", "status", status, "code", info.Code, "type", info.Type,
		"parameter", info.Param, "error_code", typed.Code, "cause_type", typed.UnderlyingCause.Type, "request_id", r.requestID)
	if len(out.Evidence) > 0 && info.Code != "" {
		out.Evidence[0].ProviderErrorCode = info.Code
	}
	out.ToolCalls, out.AssistantContent = nil, nil
	out.Failure = &typed
	out.StopReason = seam.StopReasonError
	out.TerminalEventType = seam.StreamMessageFailed
	if err := r.sink.Emit(openai.NewFailureEvent(r.req, r.nextSeq(), typed.UnderlyingCause)); err != nil {
		return out, errors.Join(typed, err)
	}
	return out, typed
}

// httpFailure handles a non-2xx reply. Rate-limit headers are logged by name
// and value (they are not secret); the body only contributes bounded fields.
func (r *run) httpFailure(ctx context.Context, resp *http.Response, out seam.DispatchOutcome) (seam.DispatchOutcome, error) {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	info := readError(raw)
	retryAfter := retryafter.FromHeaders(resp.Header, time.Now())
	if resp.StatusCode == http.StatusTooManyRequests || resp.Header.Get("Retry-After") != "" {
		r.logRateLimit(ctx, resp.Header, retryAfter)
	}
	out, err := r.fail(ctx, resp.StatusCode, info, out, retryAfter)
	httpErr := &openai.HTTPError{Code: resp.StatusCode, ProviderCode: info.Code, Param: info.Param, Message: info.Message}
	usageErr := openai.ObserveUsage(ctx, r.req.UsageObserver, nil, r.requestID, false, "http_error", source)
	err = errors.Join(err, httpErr, usageErr)
	r.completed(ctx, out, err)
	return out, err
}

func (r *run) logRateLimit(ctx context.Context, h http.Header, retryAfter *int64) {
	names := make([]string, 0, 8)
	for name := range h {
		if lower := strings.ToLower(name); strings.HasPrefix(lower, "x-ratelimit-") || strings.HasPrefix(lower, "ratelimit-") {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	attrs := []any{"retry_after_ms", retryAfterValue(retryAfter), "request_id", r.requestID}
	for _, name := range names {
		attrs = append(attrs, strings.ToLower(name), openai.BoundedMessage(h.Get(name)))
	}
	r.l.InfoContext(ctx, "openaicompat rate limit headers", attrs...)
}

func retryAfterValue(ms *int64) any {
	if ms == nil {
		return "none"
	}
	return *ms
}

// nextSeq numbers stream events after message.started (sequence 0).
func (r *run) nextSeq() int64 {
	r.n++
	return r.n
}
