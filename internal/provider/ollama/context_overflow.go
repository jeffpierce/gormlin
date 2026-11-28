package ollama

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// contextLengthExceeded is the adapter code for Ollama's context rejections.
// Ollama (v0.40.7) words them without numbers:
//
//	runner/ollamarunner: "the input length exceeds the context length"
//	llm/llama_server.go: "the prompt is longer than the context length currently
//	                      available to the model; ..." (context shift disabled)
//	llama-server passthrough: "the request exceeds the available context size, ..."
//
// Ollama only rejects when the request sets "truncate": false or the runner
// has context shift disabled. An absent truncate means true: it silently drops
// the oldest messages to fit num_ctx (server/routes.go, server/prompt.go
// chatPrompt, logged only at debug in Ollama's own log), which no response
// reports. An absent shift also means true: a reply that fills the context
// slides earlier history out of the KV cache mid-generation. Gormlin therefore
// always sends "truncate": false and "shift": false (request.go): an
// over-long request is rejected, classified here and compacted, and a reply
// that fills the context ends with done_reason "length" before num_predict,
// which markContextWindowStop names. Since Ollama v0.33, shift is a runner
// launch attribute, so a model another client loaded with the default shift
// is reloaded once when Gormlin's request arrives (server/sched.go needsReload).
const contextLengthExceeded = "context_length_exceeded"

func isContextOverflowMessage(lower string) bool {
	return strings.Contains(lower, "exceeds the context length") ||
		strings.Contains(lower, "longer than the context length") ||
		strings.Contains(lower, "exceeds the available context") ||
		strings.Contains(lower, "exceeds maximum context length")
}

// overflowOutcome attaches the one typed context-overflow error. Its limit is
// a post-failure /api/ps observation, or the exact pre-dispatch runner
// observation. Planned num_ctx is never a provider limit.
func (a *Adapter) overflowOutcome(ctx context.Context, req seam.DispatchRequest, out seam.DispatchOutcome, rejectErr error, window contextWindowPlan) (seam.DispatchOutcome, error) {
	overflow := seam.ContextOverflow{Provider: "ollama", ProviderCode: contextLengthExceeded}
	preDispatchTokens, preDispatchAt := window.observedTokens, window.observedAt
	if a.local || a.relay {
		if limit := a.loadedContextLength(ctx, req.Credential); limit != nil {
			overflow.LimitTokens, overflow.LimitSource = limit, seam.OverflowLimitFromLoadedModel
			// This existing post-failure probe is newer denominator evidence.
			// Keep it for the meter/recovery even though no input count completed.
			window.observedTokens, window.observedAt = *limit, time.Now().UTC()
			window.observationReason = seam.ContextWindowEvidenceNone
			if req.UsageObserver != nil {
				requestID := ""
				if len(out.Evidence) > 0 {
					requestID = out.Evidence[0].ProviderRequestID
				}
				observation := observeUsage(withContextWindow(nil, window), requestID, false, window.evidence())
				observation.Reason = "context_overflow_window_observed"
				rejectErr = errors.Join(rejectErr, recordUsage(ctx, req.UsageObserver, observation))
			}
		} else if window.observedTokens > 0 {
			observed := window.observedTokens
			overflow.LimitTokens, overflow.LimitSource = &observed, seam.OverflowLimitFromLoadedModel
		}
	}
	typed := provider.ContextOverflowError("ollama.chat", "Ollama", req.Binding.VendorModelID, overflow)
	if len(out.Evidence) > 0 {
		typed.UnderlyingCause.ProviderStatus, typed.UnderlyingCause.ProviderRequestID = out.Evidence[0].ProviderStatus, out.Evidence[0].ProviderRequestID
	}
	out.Failure = &typed
	var limit any
	if overflow.LimitTokens != nil {
		limit = *overflow.LimitTokens
	}
	unit := diag.UnitFrom(ctx)
	// Ollama refused input longer than its window; the turn compacts and
	// retries as a new attempt.
	unit.SetOutcome(seam.UnitOutcomeRefused)
	cause := provider.DurableCause(typed)
	if rejectErr != nil {
		// What Ollama answered, and any sink or usage write that failed with it.
		cause.Chain = append(cause.Chain, rejectErr.Error())
	}
	unit.SetCause(cause)
	note(unit, "overflow", "limit_tokens", limit, "limit_source", overflow.LimitSource,
		"pre_dispatch_observed_window", preDispatchTokens, "pre_dispatch_observed_at", preDispatchAt,
		"retained_observed_window", window.observedTokens, "retained_observed_at", window.observedAt,
		"observation_reason", window.observationReason)
	return out, errors.Join(typed, rejectErr)
}

// loadedContextLength reads the running model's context from /api/ps. Any
// failure leaves the limit unstated; it never blocks the classification.
func (a *Adapter) loadedContextLength(ctx context.Context, cred seam.CredentialHandle) *int64 {
	value, found, err := a.loadedContext(ctx, cred)
	if err != nil || !found {
		a.log.Debug("ollama loaded context unavailable", "endpoint", "/api/ps", "found", found, "cause", err)
		return nil
	}
	return &value
}

// markContextWindowStop names a reply Ollama ended because the context
// filled. With shift false the runner ends a sequence that reaches num_ctx
// with done_reason "length" (runner removeSequence DoneReasonLength), so a
// "length" stop before num_predict, or with no num_predict set, can only be
// the context window. The stop stays max_tokens; the marker lets the message
// authority show the operator that the reply is cut off.
func markContextWindowStop(u *diag.Unit, req seam.DispatchRequest, out seam.DispatchOutcome, facts map[string]int64) seam.DispatchOutcome {
	if out.StopReason != seam.StopReasonMaxTokens || len(out.Evidence) == 0 {
		return out
	}
	eval, reported := facts["eval_count"]
	if req.MaxTokens > 0 && (!reported || eval >= req.MaxTokens) {
		return out
	}
	out.Evidence[0].ProviderErrorCode = seam.ReplyStoppedAtContextWindow
	u.Set("stopped_at_context_window", true)
	u.Set("num_predict", req.MaxTokens)
	return out
}
