package webmcp

import (
	"regexp"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/webmcp"
)

var causePattern = regexp.MustCompile(`^[a-z0-9_]{1,64}$`)

// auditFailure is what a call's host audit says about how it ended, for its
// unit event (tools.Failure). A stop, a timeout or a host fault is not the
// page's answer, and an effect the host could not settle is unknown whatever
// the outcome: those must reach the operator, not read as a completed call.
// Nil means the page answered and its effect is settled.
func auditFailure(audit webmcp.Audit) *tools.Failure {
	kind := tools.FailureTool
	switch audit.Outcome {
	case seam.WebMCPOutcomeOK, seam.WebMCPOutcomeAwaitingUserSubmit:
		if !audit.EffectUncertain && audit.Delivery != seam.WebMCPDeliveryUncertain {
			return nil
		}
	case seam.WebMCPOutcomePageError, seam.WebMCPOutcomeResultTooLarge:
		// The page ran and answered (or answered too much): routine.
	case seam.WebMCPOutcomeRefused:
		kind = tools.FailureRefused
	case seam.WebMCPOutcomeCancelled:
		kind = tools.FailureCancelled
	case seam.WebMCPOutcomeTimeout:
		kind = tools.FailureTimeout
	default: // context_gone, effect_uncertain, host_error, anything new
		kind = tools.FailureHost
	}
	f := &tools.Failure{Kind: kind, Cause: seam.Cause{Code: audit.Code, Source: "tool.webmcp", Type: string(audit.Outcome)}}
	if causePattern.MatchString(audit.Cause) {
		f.Cause.Type = audit.Cause
		f.Cause.Detail = string(audit.Outcome) + ": " + audit.Cause
	}
	switch {
	case audit.EffectUncertain || audit.Delivery == seam.WebMCPDeliveryUncertain:
		f.Effect = seam.EffectUnknown
	case audit.Delivery == seam.WebMCPDeliveryNotStarted:
		f.Effect = seam.EffectNone
	}
	return f
}
