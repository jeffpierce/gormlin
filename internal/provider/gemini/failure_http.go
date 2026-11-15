package gemini

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// rejection is the adapter's classification of one Gemini error envelope. The
// sentence is fixed per case: it interpolates only Google's closed enum tokens
// (status, ErrorInfo reason), the HTTP status, a delay Gormlin computed, and the
// model ID from Gormlin's own binding. Google's free-text message stays on the
// cause (Cause detail) and on the "gemini request rejected" log line.
type rejection struct {
	code         seam.Code
	causeType    string
	retry        seam.Retryability
	presentation seam.Presentation
	sentence     string
}

func classifyRejection(e *HTTPError, model string) rejection {
	label := httpLabel(e)
	r := rejection{code: seam.CodeProviderRejected, retry: seam.RetryExplicitPolicyOnly,
		presentation: seam.PresentationOperatorAttention, causeType: "http_rejected"}
	switch {
	case e.Code == 429 || e.GoogleStatus == "RESOURCE_EXHAUSTED":
		return quotaRejection(e, model, label)
	case authReason(e.Reason) || e.Code == 401 || e.GoogleStatus == "UNAUTHENTICATED":
		r.code, r.causeType, r.presentation = seam.CodeAuthRejected, "auth_rejected", seam.PresentationUserAction
		r.sentence = "Gemini rejected this account's API key (" + label + "). Replace or re-enter the key for this account in Admin, then send again."
		if restrictedKeyReason(e.Reason) {
			r.causeType = "api_key_restricted"
			r.sentence = "This API key's restrictions block Gemini requests from Gormlin (" + label + "). In the Google Cloud console, allow the Generative Language API for the key and remove client restrictions, then send again."
		}
	case e.Reason == "SERVICE_DISABLED":
		r.causeType, r.presentation = "service_disabled", seam.PresentationUserAction
		r.sentence = "The Generative Language API is disabled for this key's Google Cloud project (" + label + "). Enable it in the Google Cloud console, then send again."
	case e.Reason == "CONSUMER_SUSPENDED":
		r.causeType, r.presentation = "project_suspended", seam.PresentationUserAction
		r.sentence = "Google has suspended the project behind this API key (" + label + "). Resolve it in the Google Cloud console, or use another account."
	case e.Code == 403 || e.GoogleStatus == "PERMISSION_DENIED":
		r.code, r.causeType = seam.CodeAuthRejected, "permission_denied"
		r.sentence = fmt.Sprintf("Gemini refused this account access to model '%s' (%s). Check that the key's project may use this model. Google's stated reason is under Cause detail.", model, label)
	case (e.Code == 404 || e.GoogleStatus == "NOT_FOUND") && strings.Contains(strings.ToLower(e.Message), "no longer available"):
		// Google keeps listing retired models; only the request says so.
		r.causeType, r.presentation = "model_retired", seam.PresentationUserAction
		r.sentence = fmt.Sprintf("Google has retired model '%s' for this account (%s), although its models list still shows it. Choose a newer model; Google's suggested replacement is under Cause detail.", model, label)
	case e.Code == 404 || e.GoogleStatus == "NOT_FOUND":
		r.causeType, r.presentation = "model_not_found", seam.PresentationUserAction
		r.sentence = fmt.Sprintf("Gemini does not recognize model '%s' for this account (%s). Refresh this account's models in Admin and choose a listed model.", model, label)
	case strings.Contains(strings.ToLower(e.Message), "missing a thought_signature"):
		// Gemini validates signatures only on the current turn's function
		// calls; the continuation contract forbids inventing one.
		r.causeType, r.presentation = "missing_thought_signature", seam.PresentationUserAction
		r.sentence = fmt.Sprintf("Gemini refused this turn because a tool call in it carries no Gemini thought signature (%s). That happens when a tool turn started on another model or account continues on model '%s'. Send a new message so the turn starts fresh here, or switch back to the original model.", label, model)
	case strings.Contains(strings.ToLower(e.Message), "image input modality is not enabled"):
		r.causeType, r.presentation = "image_input_unsupported", seam.PresentationUserAction
		r.sentence = fmt.Sprintf("Model '%s' does not accept images (%s), and this conversation includes one. Switch to a Gemini model that accepts images to continue it, or start a new conversation.", model, label)
	case strings.Contains(e.Message, "only supports Interactions API"):
		r.causeType, r.presentation = "interactions_api_only", seam.PresentationUserAction
		r.sentence = fmt.Sprintf("Model '%s' only works through Google's Interactions API, which Gormlin's Gemini route does not use (%s). Choose a Gemini chat model.", model, label)
	case e.GoogleStatus == "FAILED_PRECONDITION" && strings.Contains(strings.ToLower(e.Message), "location"):
		r.causeType, r.presentation = "location_unsupported", seam.PresentationUserAction
		r.sentence = "Gemini is not available to this account from the current location (" + label + "). Google's stated reason is under Cause detail."
	case e.GoogleStatus == "FAILED_PRECONDITION":
		r.causeType, r.presentation = "failed_precondition", seam.PresentationUserAction
		r.sentence = fmt.Sprintf("Gemini refused this request because a project precondition is not met for model '%s' (%s), often that billing must be enabled. Google's stated reason is under Cause detail.", model, label)
	case e.Code == 413:
		r.causeType, r.presentation = "request_too_large", seam.PresentationUserAction
		r.sentence = "This request is larger than Gemini accepts (" + label + "). Remove large attachments or compact the conversation, then send again."
	case e.Code >= 500:
		r.retry, r.presentation = seam.RetryCauseDependent, seam.PresentationTransient
		r.causeType = "server_error"
		r.sentence = "Gemini reported a server error (" + label + "). The request did not complete; send again shortly."
		if e.GoogleStatus == "UNAVAILABLE" || e.Code == 503 {
			r.causeType = "unavailable"
			r.sentence = "Gemini is temporarily overloaded or unavailable (" + label + "). The request did not complete; send again shortly."
		} else if e.GoogleStatus == "DEADLINE_EXCEEDED" || e.Code == 504 {
			r.causeType = "deadline_exceeded"
			r.sentence = "Gemini timed out while handling this request (" + label + "). The request did not complete; send again, or shorten the request."
		}
	case e.GoogleStatus == "INVALID_ARGUMENT" || e.Code == 400:
		r.causeType = "invalid_argument"
		r.sentence = fmt.Sprintf("Gemini rejected this request for model '%s' as invalid (%s). Google's stated reason is under Cause detail and in the log line \"gemini request rejected\".", model, label)
	default:
		r.sentence = fmt.Sprintf("Gemini rejected this request for model '%s' (%s). Google's stated reason is under Cause detail and in the log line \"gemini request rejected\".", model, label)
	}
	return r
}

func quotaRejection(e *HTTPError, model, label string) rejection {
	r := rejection{code: seam.CodeProviderRejected, retry: seam.RetryCauseDependent, presentation: seam.PresentationOperatorAttention, causeType: "resource_exhausted"}
	tier := ""
	if e.freeTier() {
		tier = " on the free tier"
	}
	switch window := e.quotaWindow(); {
	case window == "day":
		r.retry, r.presentation, r.causeType = seam.RetryExplicitPolicyOnly, seam.PresentationUserAction, "daily_quota_exhausted"
		r.sentence = fmt.Sprintf("Gemini reports the daily quota for model '%s' is used up%s (%s). It resets at midnight Pacific time. Choose another model, or raise the project's quota or billing tier in Google AI Studio.", model, tier, label)
	case window == "minute" || e.RetryDelayMS != nil:
		r.code, r.retry, r.presentation, r.causeType = seam.CodeRateLimited, seam.RetrySafeAfterBackoff, seam.PresentationTransient, "rate_limited"
		if e.RetryDelayMS != nil {
			r.sentence = fmt.Sprintf("Gemini rate-limited model '%s'%s (%s). Google requested a retry after %s; Gormlin records that provider delay for route pacing. Send again after that.", model, tier, label, humanDelay(*e.RetryDelayMS))
		} else {
			r.sentence = fmt.Sprintf("Gemini rate-limited model '%s'%s (%s) without a retry time. Gormlin applies its local route pacing policy; check again later. Google's stated reason is under Cause detail.", model, tier, label)
		}
	default:
		r.sentence = fmt.Sprintf("Gemini returned %s for model '%s' without naming which quota ran out. Wait before sending again, and check this project's quotas in Google AI Studio. Google's stated reason is under Cause detail.", label, model)
	}
	return r
}

func authReason(reason string) bool {
	return reason == "API_KEY_INVALID" || reason == "API_KEY_EXPIRED" || restrictedKeyReason(reason)
}

func restrictedKeyReason(reason string) bool {
	switch reason {
	case "API_KEY_SERVICE_BLOCKED", "API_KEY_HTTP_REFERRER_BLOCKED", "API_KEY_IP_ADDRESS_BLOCKED",
		"API_KEY_ANDROID_APP_BLOCKED", "API_KEY_IOS_APP_BLOCKED":
		return true
	}
	return false
}

func httpLabel(e *HTTPError) string {
	parts := []string{}
	if e.InBand {
		parts = append(parts, "HTTP 200 response")
		if e.Code != 0 {
			parts = append(parts, "in-band code "+strconv.Itoa(e.Code))
		}
	} else if e.Code != 0 {
		parts = append(parts, "HTTP "+strconv.Itoa(e.Code))
	}
	if e.GoogleStatus != "" {
		parts = append(parts, e.GoogleStatus)
	}
	if e.Reason != "" && e.Reason != e.GoogleStatus {
		parts = append(parts, e.Reason)
	}
	if len(parts) == 0 {
		return "no status"
	}
	return strings.Join(parts, " ")
}

func humanDelay(ms int64) string {
	switch {
	case ms < 1000:
		return "under a second"
	case ms < 120_000:
		return strconv.FormatInt((ms+999)/1000, 10) + " seconds"
	case ms < 2*3_600_000:
		return strconv.FormatInt((ms+59_999)/60_000, 10) + " minutes"
	default:
		return strconv.FormatInt((ms+3_599_999)/3_600_000, 10) + " hours"
	}
}

// rejectionFailure is the typed failure the message authority records for a
// Gemini rejection, carrying the same allowlisted HTTP evidence the shared
// classifier would add.
func rejectionFailure(e *HTTPError, model, requestID string) seam.TypedError {
	r := classifyRejection(e, model)
	cause := seam.UnderlyingCause{Source: "provider.gemini", Type: r.causeType,
		Message: rejectionCauseMessage(e), ProviderRequestID: requestID, RetryAfterMS: e.RetryDelayMS}
	if e.Status() != 0 {
		cause.ProviderStatus = strconv.Itoa(e.Status())
	}
	return seam.TypedError{Code: r.code, Phase: seam.PhaseProvider, Retryability: r.retry,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionManual, Presentation: r.presentation,
		Message: r.sentence, UnderlyingCause: cause}
}

func rejectionCauseMessage(e *HTTPError) string {
	out := "Gemini " + httpLabel(e)
	if e.QuotaID != "" {
		out += "; quota " + e.QuotaID
	}
	if e.QuotaMetric != "" {
		out += "; metric " + e.QuotaMetric
	}
	if e.RetryDelayMS != nil {
		out += "; retry after " + strconv.FormatInt(*e.RetryDelayMS, 10) + " ms"
	}
	if e.Message != "" {
		out += ": " + e.Message
	}
	return out
}
