package compatinfo

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/provider/compatdialect"
	"github.com/jeffpierce/gormlin/internal/provider/openai"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const probeChatTimeout = 60 * time.Second

type chatAttempt struct {
	Report   seam.CompatProbeAttempt
	Rejected string // bounded, internal-only parameter rejection; never returned or logged
	Stream   streamObservation
	Err      error
}

func probeBody(model, limitParam string) []byte {
	body := map[string]any{
		"model":          model,
		"messages":       []map[string]string{{"role": "user", "content": "Reply with the single word ok"}},
		"stream":         true,
		"stream_options": map[string]bool{"include_usage": true},
		"tools": []map[string]any{{"type": "function", "function": map[string]any{
			"name": "noop", "description": "Does nothing.",
			"parameters": map[string]any{"type": "object", "properties": map[string]any{}}}}},
		limitParam: 64,
	}
	raw, _ := json.Marshal(body)
	return raw
}

func chatOnce(ctx context.Context, client *http.Client, base, model, limitParam string, cred seam.HTTPCredentialHandle, ordinal int, usage *ProbeUsage) (out chatAttempt) {
	ctx, cancel := context.WithTimeout(ctx, probeChatTimeout)
	defer cancel()
	out.Report = seam.CompatProbeAttempt{Ordinal: ordinal, TokenLimitParam: limitParam, ToolResult: "unknown"}
	accounting, err := beginProbeAccounting(ctx, usage, &out.Report)
	if err != nil {
		out.Err, out.Report.Cause = err, Cause(err)
		return out
	}
	defer func() {
		accounting.finish(&out)
		// Cleanup can outlive cancellation. Preserve its actual result and the
		// provider evidence, but do not continue the command or parameter retry.
		if ctx.Err() != nil {
			out.Err = ctx.Err()
		}
	}()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/chat/completions", bytes.NewReader(probeBody(model, limitParam)))
	if err != nil {
		out.Err = typed(CauseUnavailable, 0)
		return out
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	if err := applyCred(req, cred); err != nil {
		out.Err = err
		return out
	}
	safe := *client
	safe.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if err := accounting.BeforeEffect(ctx, seam.UsageEffect{ObservedAt: time.Now().UTC()}); err != nil {
		out.Err = typed("usage_effect_refused", 0)
		if ctx.Err() != nil {
			out.Err = ctx.Err()
		}
		return out
	}
	if err := accounting.DispatchStarted(ctx, time.Now().UTC()); err != nil {
		out.Err = typed("usage_dispatch_refused", 0)
		if ctx.Err() != nil {
			out.Err = ctx.Err()
		}
		return out
	}
	resp, err := safe.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			out.Err = ctx.Err()
		} else {
			out.Err = typed(CauseUnavailable, 0)
		}
		return out
	}
	defer resp.Body.Close()
	out.Report.HTTPStatus = resp.StatusCode
	out.Report.ProviderRequestID = openai.BoundedRequestID(resp.Header.Get("x-request-id"))
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		out.Stream = observeProbeStream(ctx, resp.Body, func(observed streamObservation) error {
			accounting.streamFacts(observed)
			id := observed.RequestID
			if out.Report.ProviderRequestID != "" {
				id = out.Report.ProviderRequestID
			}
			return openai.ObserveUsage(ctx, accounting, observed.Usage, id, false, "stream_incomplete", probeUsageSource)
		})
		out.Err = out.Stream.Err
		if out.Stream.complete() {
			out.Report.ToolResult = "accepted_request"
		}
		return out
	}
	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, (8<<10)+1))
	out.Err = statusError(resp.StatusCode)
	if resp.StatusCode < 500 && resp.StatusCode != http.StatusUnauthorized && resp.StatusCode != http.StatusForbidden &&
		resp.StatusCode != http.StatusPaymentRequired && resp.StatusCode != http.StatusTooManyRequests {
		out.Err = typed("probe_http_rejected", resp.StatusCode)
	}
	if readErr == nil && len(raw) <= 8<<10 {
		out.Stream.errorBodyUsage(raw)
	}
	if ctx.Err() != nil {
		out.Err = ctx.Err()
	}
	if readErr != nil || len(raw) > 8<<10 {
		return out
	}
	out.Rejected = strings.ToLower(string(raw))
	out.Report.RejectionCode, out.Report.RejectionParam = openai.RejectionFields(bytes.NewReader(raw))
	if out.Report.RejectionParam == "tools" {
		out.Report.ToolResult = "rejected_parameter"
	}
	return out
}

type chatObservation struct {
	Dialect  compatdialect.Dialect
	Attempts []seam.CompatProbeAttempt
	Err      error
}

// The only retry is the existing token-parameter correction. Every HTTP request
// receives fresh admission/accounting; save or accounting failures never replay it.
func probeChat(ctx context.Context, client *http.Client, settings providerconfig.CompatSettings, model string,
	cred seam.HTTPCredentialHandle, usage *ProbeUsage) chatObservation {
	host, param := hostOf(settings.BaseURL), compatdialect.MaxCompletionTokens
	var final chatAttempt
	var obs chatObservation
	for attempt := 1; attempt <= 2; attempt++ {
		started := time.Now()
		final = chatOnce(ctx, client, settings.BaseURL, model, param, cred, attempt, usage)
		obs.Attempts = append(obs.Attempts, final.Report)
		slog.Info("compat probe chat attempt", "module", "provider.compatinfo", "host", host, "model", model,
			"step", "chat_stream", "attempt", attempt, "attempt_id", final.Report.AttemptID, "token_limit_param", param,
			"status", final.Report.HTTPStatus, "dispatched", final.Report.Dispatched, "cause", final.Report.Cause,
			"valid_chunks", final.Report.ValidChunks, "terminal", final.Report.Terminal, "stream_complete", final.Report.StreamComplete,
			"accounting_state", final.Report.AccountingState, "accounting_cause", final.Report.AccountingCause, "duration_ms", time.Since(started).Milliseconds())
		accounted := (final.Report.AccountingState == "recorded" || final.Report.AccountingState == "not_configured") && final.Report.AccountingCause == ""
		if attempt == 1 && ctx.Err() == nil && !abort(final.Err) && accounted && final.Report.HTTPStatus == http.StatusBadRequest &&
			strings.Contains(final.Rejected, compatdialect.MaxCompletionTokens) {
			param = compatdialect.MaxTokens
			continue
		}
		break
	}
	obs.Err = final.Err
	// A model accepting this request says nothing about other models' tool
	// capability. Keep that evidence in Attempts, not the route-wide dialect.
	if final.Stream.complete() {
		obs.Dialect.TokenLimitParam = compatdialect.Observe(param)
		obs.Dialect.StreamUsage = final.Stream.usageField()
		obs.Dialect.ReasoningField = final.Stream.reasoningField()
	}
	return obs
}
