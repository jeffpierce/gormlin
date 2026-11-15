package openai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const responsesSource = "openai.responses"

// hostEstimateEffect is the consequence of a failed turn with no provider
// usage: the usage store prices a request that reached the provider from the
// host's own estimate (message.hostUsageEstimate) and marks the row estimated.
const hostEstimateEffect = "usage log prices this turn from the host request and streamed-output estimate and marks it estimated"

// responseRejection names why Gormlin refused a terminal response that OpenAI
// had already produced, and counted. The code rides the usage observation
// reason; the message stays the operator-facing cause text.
type responseRejection struct{ code, message string }

func (r *responseRejection) Error() string { return r.message }

func rejectResponse(code, message string) error {
	return &responseRejection{code: code, message: message}
}

func responsesUsageView(value *responsesUsage) (*seam.Usage, error) {
	if value == nil {
		return nil, nil
	}
	chat := &usageWire{PromptTokens: value.InputTokens, CompletionTokens: value.OutputTokens, TotalTokens: value.TotalTokens}
	chat.PromptDetails.CachedTokens = value.InputDetails.CachedTokens
	chat.PromptDetails.CacheWriteTokens = value.InputDetails.CacheWriteTokens
	chat.CompletionDetails.ReasoningTokens = value.OutputDetails.ReasoningTokens
	usage, err := usageView(chat)
	if usage != nil {
		usage.Source = responsesSource
	}
	return usage, err
}

// keepTerminalUsage reads the usage a terminal response object carries into
// out the moment the object is parsed, so every later exit (a Gormlin
// rejection, a stream error or cancel before EOF) keeps what OpenAI counted.
// Invalid usage is logged once and marked, so the receipt names it.
func keepTerminalUsage(ctx context.Context, response responsesWire, out *seam.DispatchOutcome) error {
	obs := obsFrom(ctx)
	obs.noteTerminal(response.Status, response.IncompleteDetails.Reason)
	usage, err := responsesUsageView(response.Usage)
	if err != nil {
		obs.usageInvalid(err)
		return err
	}
	out.Usage = withObservedServiceTier(usage, responsesSource, response.ServiceTier)
	return nil
}

// terminalResponseUsage reads the usage and service tier a response.failed
// event's response object carries. A bare error event has no response object.
func terminalResponseUsage(ctx context.Context, raw json.RawMessage) *seam.Usage {
	if len(raw) == 0 {
		return nil
	}
	var terminal struct {
		Status            string          `json:"status"`
		ServiceTier       string          `json:"service_tier"`
		IncompleteDetails json.RawMessage `json:"incomplete_details"`
		Usage             *responsesUsage `json:"usage"`
	}
	obs := obsFrom(ctx)
	if err := json.Unmarshal(raw, &terminal); err != nil {
		obs.warn(fmt.Errorf("openai: failed response object unreadable for usage: %w", err))
		return nil
	}
	var incomplete struct {
		Reason string `json:"reason"`
	}
	_ = json.Unmarshal(terminal.IncompleteDetails, &incomplete)
	obs.noteTerminal(terminal.Status, incomplete.Reason)
	usage, err := responsesUsageView(terminal.Usage)
	if err != nil {
		obs.usageInvalid(err)
		return nil
	}
	return withObservedServiceTier(usage, responsesSource, terminal.ServiceTier)
}

// observeDispatchUsage records what a dispatch counted. OpenAI reports
// Responses usage only on the terminal response object, so counters found
// there are the provider's final count for the request even when the response
// ended incomplete or failed, or Gormlin rejected it. Counter completeness is
// independent of whether the turn was accepted (the Anthropic rule), which
// lets cost, limits and the context meter see a failed turn's tokens. A zero
// input count is not a final count for a real request: it stays incomplete so
// the context meter keeps the prior measurement instead of reading 0.
func observeDispatchUsage(ctx context.Context, observer seam.UsageObserver, out seam.DispatchOutcome, requestID string, dispatchErr error, source string) error {
	accepted := dispatchErr == nil && out.TerminalEventType == seam.StreamMessageCompleted
	if source != responsesSource || accepted {
		complete := accepted
		if obs := obsFrom(ctx); obs != nil && source != responsesSource {
			complete = complete || obs.chatUsageFinal
		}
		return observeUsageSource(ctx, observer, out.Usage, requestID, complete, "", source)
	}
	o, err := usageObservation(out.Usage, requestID, true, "", source)
	if err != nil {
		return err
	}
	obs := obsFrom(ctx)
	kind := responsesFailureKind(obs, out, dispatchErr)
	switch {
	case obs.usageWasInvalid():
		o.Reason = "usage_invalid;" + kind
	case o.Complete && *o.Counters.InputTokens > 0:
		o.Reason = "provider_final;" + kind
	case o.Complete:
		o.Complete = false
		o.Reason = "usage_zero_input;" + kind
	case hasTokenCounter(o.Counters):
		o.Reason = "usage_incomplete;" + kind
	default:
		o.Reason = "provider_usage_absent;" + kind
	}
	obs.failedTurnUsage(ctx, o)
	if observer == nil {
		return nil
	}
	return observer.Observe(context.WithoutCancel(ctx), o)
}

// responsesFailureKind names who ended the turn and why, from bounded codes
// only: Gormlin's rejection code, or the provider's terminal status/cause.
func responsesFailureKind(obs *dispatchObs, out seam.DispatchOutcome, err error) string {
	var rejected *responseRejection
	switch {
	case errors.As(err, &rejected):
		return "gormlin_rejected:" + rejected.code
	case out.Failure != nil:
		status, reason := obs.terminal()
		cause := boundedCode(out.Failure.UnderlyingCause.Type)
		if status != "" {
			if reason != "" {
				return "response_" + status + ":" + reason
			}
			if cause != "" {
				return "response_" + status + ":" + cause
			}
			return "response_" + status
		}
		if cause == "" {
			cause = "unclassified"
		}
		return "provider_ended:" + cause
	case errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded):
		return "cancelled"
	case err != nil:
		return "stream_error"
	}
	return "terminal_not_completed"
}

func hasTokenCounter(c seam.UsageCounters) bool {
	return c.InputTokens != nil || c.OutputTokens != nil || c.TotalTokens != nil
}

// noteTerminal keeps the terminal response object's bounded status and
// incomplete reason for this dispatch's failure receipt.
func (o *dispatchObs) noteTerminal(status, incompleteReason string) {
	if o != nil {
		o.status, o.incompleteReason = boundedCode(status), boundedCode(incompleteReason)
	}
}

// usageInvalid logs, once per dispatch, a terminal usage object Gormlin could
// not read (a negative counter), and marks it so the failed-turn receipt says
// usage_invalid rather than absent.
func (o *dispatchObs) usageInvalid(err error) {
	if o == nil || o.invalidUsage {
		return
	}
	o.invalidUsage = true
	o.warn(fmt.Errorf("openai: terminal usage invalid: %w", err))
}

func (o *dispatchObs) usageWasInvalid() bool { return o != nil && o.invalidUsage }

func (o *dispatchObs) terminal() (string, string) {
	if o == nil {
		return "", ""
	}
	return o.status, o.incompleteReason
}

// failedTurnUsage logs, at the decision point, what the usage log now holds for
// a Responses turn that did not complete: the provider's counts, or none.
func (o *dispatchObs) failedTurnUsage(ctx context.Context, u seam.UsageObservation) {
	if o == nil {
		return
	}
	attrs := []any{"receipt", true, "request_id", u.ProviderRequestID, "reason", u.Reason,
		"response_status", o.status, "incomplete_reason", o.incompleteReason,
		"service_tier", u.ObservedServiceTier, "elapsed_ms", o.elapsedMS()}
	if o.invalidUsage {
		o.log.WarnContext(ctx, "openai failed turn carried invalid provider usage; tokens unknown", append(attrs, "effect", hostEstimateEffect)...)
		return
	}
	if !hasTokenCounter(u.Counters) {
		if strings.HasSuffix(u.Reason, ";cancelled") {
			// The operator or a run stopped the stream before OpenAI's terminal event: by design.
			o.log.InfoContext(ctx, "openai cancelled turn carried no provider usage", append(attrs, "effect", hostEstimateEffect)...)
			return
		}
		o.log.WarnContext(ctx, "openai failed turn carried no provider usage; tokens unknown", append(attrs, "effect", hostEstimateEffect)...)
		return
	}
	attrs = append(attrs, "usage_complete", u.Complete, counterAttr("input_tokens", u.Counters.InputTokens),
		counterAttr("output_tokens", u.Counters.OutputTokens), counterAttr("total_tokens", u.Counters.TotalTokens),
		counterAttr("reasoning_tokens", u.Counters.ReasoningTokens), counterAttr("cached_tokens", u.Counters.CacheReadTokens))
	o.log.InfoContext(ctx, "openai usage retained for failed turn", attrs...)
}

func counterAttr(name string, value *int64) slog.Attr {
	if value == nil {
		return slog.String(name, "not_reported")
	}
	return slog.Int64(name, *value)
}
