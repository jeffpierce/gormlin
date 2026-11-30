package provider

import (
	"strconv"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// DurableCause projects a provider's typed failure onto a unit cause that is
// safe to keep. A provider's response text can echo the prompt even after
// credential redaction, so neither UnderlyingCause.Message nor its CauseChain
// (both may hold that text) reaches the event. Detail is the Gormlin-authored
// TypedError.Message; the chain holds only bounded, typed facts. Source, Type
// and the chain's values can still be copied from a host's error body (a
// rejected parameter name, an error type token), so each goes through the
// operator-summary redactor, which is stricter than the one diag applies to
// every cause when it writes the event.
func DurableCause(typed seam.TypedError) seam.Cause {
	uc := typed.UnderlyingCause
	c := seam.Cause{Code: typed.Code, Source: redacted(uc.Source), Type: redacted(uc.Type), Phase: typed.Phase,
		Retryability: typed.Retryability, Detail: redacted(typed.Message)}
	add := func(name, value string) {
		if value != "" {
			c.Chain = append(c.Chain, name+"="+redacted(value))
		}
	}
	add("reason", uc.Reason)
	add("provider_status", uc.ProviderStatus)
	add("provider_request_id", uc.ProviderRequestID)
	if uc.RetryAfterMS != nil {
		add("retry_after_ms", strconv.FormatInt(*uc.RetryAfterMS, 10))
	}
	if uc.Message != "" {
		add("underlying_message_bytes", strconv.Itoa(len(uc.Message)))
	}
	return c
}

func redacted(s string) string {
	out, _ := diag.RedactOperatorSummary(s)
	return out
}
