package providerhost

import (
	"errors"
	"strings"
	"unicode"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// accountMessages words every account-update refusal: what happened and what
// to do. Each names its specific cause; none says "check Admin".
var accountMessages = map[string]string{
	"account_activation_pending":         "The account change has an unconfirmed publication outcome. Its prior and replacement keys are retained. Retry after the runtime can reconcile its settings; no further account mutation will run before recovery.",
	"account_admin_unavailable":          "Account changes are unavailable until the provider runtime finishes starting. Nothing was changed.",
	"account_request_invalid":            "This account change was not well formed. Nothing was changed.",
	"account_key_missing":                "Paste the new key before saving. Nothing was changed.",
	"account_key_too_large":              "That key is far larger than any provider key. Nothing was changed.",
	"account_command_cancelled":          "The account change was cancelled before it started. Nothing was changed.",
	"account_configuration_unavailable":  "Gormlin could not read its provider settings. Nothing was changed.",
	"account_not_found":                  "That account is no longer in the provider settings. Refresh to see the current accounts.",
	"account_is_standing_agent_default":  "A standing agent uses one of this account's models as its default. Give that agent another default model, then remove the account. You can disable it now instead.",
	"standing_agent_default_unavailable": "Gormlin could not read a standing agent's default model, so it cannot tell whether removing this account would break it. Nothing was changed.",
	"account_source_lookup_unavailable":  "Gormlin could not read where this account's credential comes from. Nothing was changed.",
	"account_has_no_key":                 "This account does not use a pasted or environment key, so there is no key to replace. A Codex account signs in with ChatGPT (use Sign in); a Claude subscription account uses the Claude Code sign-in.",
	"account_key_routes_ambiguous":       "This account has more than one keyed route, so Gormlin cannot tell which key to replace. Nothing was changed.",
	"account_credential_missing":         "This account's credential reference is missing from its settings. Remove the account and add it again.",
	"account_key_rejected":               "The provider rejected the new key. Nothing was changed; the account keeps its current key.",
	"account_not_active_for_conversion":  "Enable this account first: switching it from its environment key to a pasted key happens as part of activating it.",
	"account_key_store_unavailable":      "Gormlin could not store the new key in its protected store. The account keeps its current key.",
	"account_readback_unavailable":       "The change was saved, but Gormlin could not read back the current provider settings. Refresh to see them.",
	"account_key_rollback_failed":        "The new key was stored, but this account's activation did not apply and Gormlin could not put the previous key back, so the stored key no longer matches the active account. The previous material is retained for recovery; retry the account change after restoring settings access.",

	// The probe refusals. An aborted probe is worded by probeFailureMessage.
	"account_probe_routes_ambiguous":       "This account has more than one OpenAI-compatible route, so Gormlin cannot tell which host to probe. Nothing was changed.",
	"account_has_no_probe":                 "This account has no OpenAI-compatible host to probe. Nothing was changed.",
	"account_probe_model_required":         "Enter the model id to probe with, at most 256 characters. Nothing was changed.",
	"account_probe_settings_invalid":       "This account's saved host settings could not be read or updated, so the probe result was not recorded. Nothing was changed.",
	"account_probe_route_unavailable":      "This account's route is not available right now, so the probe did not run. Nothing was changed.",
	"account_probe_credential_unavailable": "Gormlin could not read this account's stored key, so the probe did not run. Nothing was changed.",
}

func accountError(code seam.Code, cause string) error {
	message, ok := accountMessages[cause]
	if !ok {
		message = "The account change was not applied (" + cause + ")."
	}
	return accountErrorMessage(code, cause, message)
}

func accountErrorMessage(code seam.Code, cause, message string) error {
	refusal := seam.RefusalPolicyHold
	switch code {
	case seam.CodeProtocolUnqualified:
		refusal = seam.RefusalMalformedRequest
	case seam.CodeRouteUnavailable:
		refusal = seam.RefusalDependencyUnavailable
	case seam.CodeCancelled:
		refusal = seam.RefusalCancelled
	case seam.CodeAuthRejected:
		refusal = seam.RefusalAuthRejected
	case seam.CodeCredentialUnavailable:
		refusal = seam.RefusalCredentialUnavailable
	case seam.CodeConfigStale:
		refusal = seam.RefusalRevisionConflict
	}
	return seam.TypedError{Code: code, Phase: seam.PhaseValidation, Retryability: seam.RetryNever,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
		Message: message, CauseType: refusal,
		UnderlyingCause: seam.UnderlyingCause{Source: "provider-account-admin", Type: cause, Message: message}}
}

// accountActivationError keeps the activation owner's own typed cause when
// it has one, so the operator sees why the runtime refused, not a summary.
// Otherwise it names the closed cause. "Nothing was changed" is true here:
// a replacement key was already put back (rollbackKey) before this runs.
func accountActivationError(err error, cause string) error {
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.Message != "" {
		return typed
	}
	var pointer *seam.TypedError
	if errors.As(err, &pointer) && pointer != nil && pointer.Message != "" {
		return *pointer
	}
	return accountErrorMessage(seam.CodeRouteUnavailable, "account_activation_failed",
		"The provider runtime did not accept this change ("+cause+"). Nothing was changed.")
}

// accountRouteAvailability is the readback state of the account's routes for
// the applied receipt: route id to availability ("absent" once removed).
func accountRouteAvailability(topology seam.ProviderTopology, routes []string) map[string]string {
	out := make(map[string]string, len(routes))
	for _, id := range routes {
		out[id] = "absent"
		for _, route := range topology.Routes {
			if route.ID == id {
				out[id] = string(route.Availability)
			}
		}
	}
	return out
}

func boundedCause(err error) string {
	_, cause := enrollmentFailureCategory(err)
	return cause
}

// boundedDetail is a bounded, single-line error text for a log line. Provider
// graph validation text names configuration identities and labels only.
func boundedDetail(err error) string {
	if err == nil {
		return ""
	}
	text := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, err.Error())
	if len(text) > 300 {
		text = text[:300]
	}
	return text
}
