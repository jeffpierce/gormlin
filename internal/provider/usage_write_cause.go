package provider

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// UsageWriteCause keeps a failed usage write on an attempt's cause. The write
// is a separate durable effect from the provider's answer, so it is kept
// whatever ended the attempt: with an explicit cause already set (a rejection,
// a stop the provider named) it joins that cause's chain; with none it is the
// cause, because diag's own chain walk stops at a joined error and would drop
// it. dispatchErr is the attempt's error without the usage write's, used when
// no explicit cause was set. The entry is typed where the write's error is (its
// code, source and type) and otherwise its redacted, bounded text.
func UsageWriteCause(explicit seam.Cause, dispatchErr, usageErr error) seam.Cause {
	entry := "usage_observation_error=" + UsageWriteFact(usageErr)
	c := explicit
	if c.IsZero() {
		switch {
		case dispatchErr != nil:
			c = DispatchErrorCause(dispatchErr)
		default:
			return seam.Cause{Source: "provider.usage", Type: "usage_write_failed", Phase: seam.PhaseCommit,
				Detail: "The usage record for this attempt could not be written; nothing retries it.",
				Chain:  []string{entry}}
		}
	}
	c.Chain = append(append([]string(nil), c.Chain...), entry)
	return c
}

// DispatchErrorCause is an attempt error as a cause that keeps no provider
// text: a typed failure through DurableCause, anything else as its redacted
// text.
func DispatchErrorCause(err error) seam.Cause {
	var typed seam.TypedError
	if errors.As(err, &typed) {
		return DurableCause(typed)
	}
	return seam.Cause{Source: "provider.dispatch", Type: "dispatch_error", Detail: redacted(err.Error())}
}

// UsageWriteFact is a usage write failure as one bounded fact: the typed
// error's code and type where it has them, otherwise its redacted text.
func UsageWriteFact(err error) string {
	var typed seam.TypedError
	if errors.As(err, &typed) {
		fact := string(typed.Code)
		if t := typed.UnderlyingCause.Type; t != "" {
			fact += ":" + redacted(t)
		}
		if fact != "" {
			return fact
		}
	}
	return redacted(err.Error())
}
