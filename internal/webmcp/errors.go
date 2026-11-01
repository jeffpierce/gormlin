package webmcp

import (
	"github.com/jeffpierce/gormlin/internal/seam"
)

// fail builds the host-authored failure every refusal returns.
func fail(code seam.Code, cause, detail string) *seam.WebMCPError {
	detail, _ = clipBytes(detail, 256)
	return &seam.WebMCPError{Code: code, Cause: cause, Detail: detail}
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
