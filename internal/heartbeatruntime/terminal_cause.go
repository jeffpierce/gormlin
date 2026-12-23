package heartbeatruntime

import (
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// TypedError.Error is the wire contract's redacted operator summary. Retain
// that actual cause within the occurrence store's bound, never provider bodies.
func terminalCause(result *seam.Result) string {
	if result.Outcome == seam.OutcomeCompleted {
		return ""
	}
	if result.Error == nil {
		return string(result.Outcome)
	}
	return boundCause(result.Error.Error())
}

func boundCause(cause string) string {
	if len(cause) > 2048 {
		cause = cause[:2048]
		for !utf8.ValidString(cause) {
			cause = cause[:len(cause)-1]
		}
	}
	return cause
}
