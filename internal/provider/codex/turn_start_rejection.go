package codex

import (
	"errors"
	"strconv"
	"strings"

	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// turnStartRejected recognizes a named turn/start refusal in any phase. The
// managed transport has already turned Codex's JSON-RPC rejection into this
// typed error (managedTransport.rpcFailure); a direct transport still returns
// the raw CapturedAuthError, which is named here the same way.
func turnStartRejected(err error) (seam.TypedError, bool) {
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.UnderlyingCause.Source == "provider.codex.request" &&
		typed.UnderlyingCause.Type == "turn_start_rejected" {
		return typed, true
	}
	var pointer *seam.TypedError
	if errors.As(err, &pointer) && pointer != nil && pointer.UnderlyingCause.Source == "provider.codex.request" &&
		pointer.UnderlyingCause.Type == "turn_start_rejected" {
		return *pointer, true
	}
	return turnStartRejection(err)
}

// turnStartRejection names a JSON-RPC refusal of turn/start instead of the
// generic "provider unavailable". Invalid-request codes are definitive: Codex
// did not start a turn, so nothing ran and nothing was billed.
func turnStartRejection(err error) (seam.TypedError, bool) {
	var rejected *appserver.CapturedAuthError
	if !errors.As(err, &rejected) || rejected == nil || rejected.Cause != "request_rejected" || rejected.Code == 0 {
		return seam.TypedError{}, false
	}
	reason := "unclassified"
	for _, marker := range rejected.CauseChain {
		if name, ok := strings.CutPrefix(marker, "codex_error_info:"); ok {
			reason = codexErrorReason(name)
			break
		}
		if class, ok := strings.CutPrefix(marker, "rejection:"); ok {
			reason = class
		}
	}
	definitive := rejected.Code == -32600 || rejected.Code == -32601 || rejected.Code == -32602
	phase := seam.PhaseProvider
	ran := "Codex may have started the turn; check the conversation before sending again."
	if definitive {
		phase, ran = seam.PhaseValidation, "No model turn ran; your conversation is saved."
	}
	code := strconv.FormatInt(rejected.Code, 10)
	return seam.TypedError{
		Code: seam.CodeProviderRejected, Phase: phase,
		Retryability: seam.RetryExplicitPolicyOnly, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionManual, Presentation: seam.PresentationOperatorAttention,
		Message: "Codex refused to start this turn: " + turnStartReasonText(reason, rejected.Code) + " (JSON-RPC " + code + "). " + ran,
		UnderlyingCause: seam.UnderlyingCause{Source: "provider.codex.request", Type: "turn_start_rejected",
			Reason: reason, ProviderStatus: "rpc:" + code},
	}, true
}

func turnStartReasonText(reason string, code int64) string {
	switch reason {
	case "input_too_large":
		return "the message or its attachments are larger than Codex accepts"
	case "model_unavailable":
		return "Codex does not accept the selected model for this account; choose another Codex model"
	case "effort_invalid":
		return "the selected effort level is not valid for this model; choose another effort"
	case "image_rejected":
		return "an attached image was rejected; remove or replace it"
	case "not_authenticated", "unauthorized":
		return "Codex is not signed in; run `codex login` (Sign in with ChatGPT) and send again"
	case "turn_already_active", "active_turn_not_steerable":
		return "another Codex turn is still running in this thread; wait for it or stop it"
	case "usage_limit_exceeded":
		return "the ChatGPT plan's Codex usage limit is reached"
	case "unclassified":
		if code == -32603 {
			return "Codex reported an internal error while starting the turn"
		}
		return "Codex rejected the request without a reason Gormlin recognizes"
	}
	return "Codex rejected the request (" + reason + ")"
}
