package webmcp

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// fail builds the host-authored failure every refusal returns.
func fail(code seam.Code, cause, detail string) *seam.WebMCPError {
	detail, _ = clipBytes(detail, 256)
	return &seam.WebMCPError{Code: code, Cause: cause, Detail: detail}
}

// asWebMCP returns err as the typed error. Every error this package returns is
// one; anything else is a programming error and is surfaced as such.
func asWebMCP(err error) *seam.WebMCPError {
	var typed *seam.WebMCPError
	if errors.As(err, &typed) {
		return typed
	}
	return nil
}

// outcomeOf names the audit outcome of a failure code.
func outcomeOf(code seam.Code) seam.WebMCPOutcome {
	switch code {
	case seam.CodeWebMCPTimeout:
		return seam.WebMCPOutcomeTimeout
	case seam.CodeWebMCPContextGone:
		return seam.WebMCPOutcomeContextGone
	case seam.CodeWebMCPCancelled, seam.CodeWebMCPConsentInterrupted:
		return seam.WebMCPOutcomeCancelled
	case seam.CodeWebMCPResultTooLarge:
		return seam.WebMCPOutcomeResultTooLarge
	case seam.CodeWebMCPPageError:
		return seam.WebMCPOutcomePageError
	}
	return seam.WebMCPOutcomeRefused
}
