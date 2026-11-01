package outcome

import (
	"context"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/seam"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Classify preserves the host's existing evidence mapping for shared consumers.
// This extraction does not claim complete cause-specific outcome policy.
func Classify(_ context.Context, ev seam.ClassificationEvidence) seam.TypedError {
	code := seam.CodeRouteUnavailable
	switch {
	case ev.Outcome == seam.OutcomeCancelled || ev.Phase == seam.PhaseCancellation:
		code = seam.CodeCancelled
	case ev.Phase == seam.PhaseCredential:
		code = seam.CodeCredentialUnavailable
	case transportEvidence(ev.Evidence):
		// The adapter reported a transport-level failure (e.g. the codex
		// child could not be started): the stream never began, so this is
		// route-unavailable, not a lost terminal.
		code = seam.CodeRouteUnavailable
	case ev.Phase == seam.PhaseStream, ev.Outcome == seam.OutcomeInterrupted:
		code = seam.CodeStreamTerminalLost
	case ev.Phase == seam.PhaseProvider && ObservedTemporaryRateLimit(ev.Evidence):
		code = seam.CodeRateLimited
	case ev.Phase == seam.PhaseProvider:
		code = seam.CodeProviderRejected
	}
	defaults, _ := seam.DefaultsFor(code)
	cause := seam.UnderlyingCause{
		Source: "cmd/gormlin.hostClassifier", Type: "classified_from_evidence",
		Message: fmt.Sprintf("phase=%s outcome=%s terminal=%s", ev.Phase, ev.Outcome, ev.TerminalEventType),
	}
	if ev.Cause != nil {
		cause = *ev.Cause
	}
	cause = observedHTTPCause(cause, ev.Evidence)
	typed := seam.TypedError{
		Code:            code,
		Phase:           ev.Phase,
		Retryability:    defaults.Retryability,
		Fallback:        seam.FallbackNotApplicable,
		Resumption:      seam.ResumptionManual,
		Presentation:    defaults.Presentation,
		Message:         presentationMessage(code, ev, defaults.Meaning),
		UnderlyingCause: cause,
	}
	if ev.Phase == seam.PhaseProvider && (ObservedAccountQuotaHold(ev.Evidence) || codexAccountHold(ev)) {
		// A quota hold needs account action. A delay is not permission to
		// retry the same paid request or a promise that time will clear it.
		typed.Retryability = seam.RetryExplicitPolicyOnly
		typed.Presentation = seam.PresentationUserAction
	}
	return typed
}

// These predicates share the adapter's closed-set evidence with future-send
// pacing. HTTP 429 by itself never establishes a temporary limit or quota hold.
func ObservedAccountQuotaHold(evidence []seam.Evidence) bool {
	return observedOpenAI429Code(evidence) == "insufficient_quota" ||
		observedAnthropic429Code(evidence) == "enforced_spend_limit_reached" ||
		observedOllama429Code(evidence) == "usage_limit_reached"
}

func ObservedTemporaryRateLimit(evidence []seam.Evidence) bool {
	return observedOpenAI429Code(evidence) == "rate_limit_exceeded" ||
		observedAnthropic429Code(evidence) == "rate_limit_error" ||
		observedOllama429Code(evidence) == "rate_limited"
}

func observedAnthropic429Code(evidence []seam.Evidence) string {
	if observedHTTPFailure(evidence) != http.StatusTooManyRequests {
		return ""
	}
	code := ""
	for _, row := range evidence {
		if !inferenceHTTPSource(row.Source) {
			continue
		}
		if row.Source != "anthropic.messages" ||
			(row.ProviderErrorCode != "rate_limit_error" && row.ProviderErrorCode != "enforced_spend_limit_reached") ||
			(row.ProviderErrorCode == "rate_limit_error" && row.RetryAfterMS == nil) ||
			(row.ProviderErrorCode == "enforced_spend_limit_reached" && row.RetryAfterMS != nil) ||
			(row.RetryAfterMS != nil && (*row.RetryAfterMS < 0 || *row.RetryAfterMS > int64((24*time.Hour)/time.Millisecond))) {
			return ""
		}
		if code != "" && code != row.ProviderErrorCode {
			return ""
		}
		code = row.ProviderErrorCode
	}
	return code
}

func observedOpenAI429Code(evidence []seam.Evidence) string {
	if observedHTTPFailure(evidence) != http.StatusTooManyRequests {
		return ""
	}
	code := ""
	for _, row := range evidence {
		if !inferenceHTTPSource(row.Source) {
			continue
		}
		if row.Source != "openai.responses" && row.Source != "openai.chat.completions" {
			return ""
		}
		if row.ProviderErrorCode != "insufficient_quota" && row.ProviderErrorCode != "rate_limit_exceeded" {
			return ""
		}
		if code != "" && code != row.ProviderErrorCode {
			return ""
		}
		code = row.ProviderErrorCode
	}
	return code
}

// observedHTTPCause carries only allowlisted HTTP evidence into the typed
// cause. Retry-After is a wait hint, never permission to repeat this attempt.
func observedHTTPCause(cause seam.UnderlyingCause, evidence []seam.Evidence) seam.UnderlyingCause {
	status := observedHTTPFailure(evidence)
	if status == 0 {
		return cause
	}
	if cause.ProviderStatus == "" {
		cause.ProviderStatus = strconv.Itoa(status)
	}
	const maxRetryAfterMS = int64(24 * 60 * 60 * 1000)
	var observedDelay *int64
	conflictingDelay := false
	var observedRequestID string
	conflictingRequestID := false
	for _, row := range evidence {
		if !inferenceHTTPSource(row.Source) {
			continue
		}
		if row.ProviderRequestID != "" && len(row.ProviderRequestID) <= 512 && !strings.ContainsAny(row.ProviderRequestID, "\r\n") {
			if observedRequestID != "" && observedRequestID != row.ProviderRequestID {
				conflictingRequestID = true
			} else {
				observedRequestID = row.ProviderRequestID
			}
		}
		if row.RetryAfterMS != nil && *row.RetryAfterMS >= 0 && *row.RetryAfterMS <= maxRetryAfterMS {
			value := *row.RetryAfterMS
			if observedDelay != nil && *observedDelay != value {
				conflictingDelay = true
			} else {
				observedDelay = &value
			}
		}
	}
	if cause.ProviderRequestID == "" && !conflictingRequestID {
		cause.ProviderRequestID = observedRequestID
	}
	if !conflictingDelay && observedDelay != nil {
		cause.RetryAfterMS = observedDelay
	}
	return cause
}

// transportEvidence reports whether any adapter evidence row names a
// transport-level failure (the "transport_error:" status class both provider
// adapters emit for dial/send failures).
func transportEvidence(evidence []seam.Evidence) bool {
	for _, e := range evidence {
		if strings.HasPrefix(e.ProviderStatus, "transport_error:") {
			return true
		}
	}
	return false
}
