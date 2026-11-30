package webmcp

import (
	"regexp"
	"strings"

	"github.com/jeffpierce/gormlin/internal/diag"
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
	// A host cause is a name, or a name and its qualifier ("undeliverable:stale",
	// "post_failed:renderer_gone"): the name is the type, and the whole cause
	// stays in the detail so the qualifier is never dropped.
	name, qualifier, qualified := strings.Cut(audit.Cause, ":")
	if causePattern.MatchString(name) && (!qualified || causePattern.MatchString(qualifier)) {
		f.Cause.Type = name
		f.Cause.Detail = string(audit.Outcome) + ": " + audit.Cause
	} else if causePattern.MatchString(name) {
		f.Cause.Type = name
		f.Cause.Detail = string(audit.Outcome) + ": " + name + " (qualifier not a plain name, left out)"
	}
	switch {
	case audit.EffectUncertain || audit.Delivery == seam.WebMCPDeliveryUncertain:
		f.Effect = seam.EffectUnknown
	case audit.Delivery == seam.WebMCPDeliveryNotStarted:
		f.Effect = seam.EffectNone
	}
	return f
}

// withHostDetail adds what the host said about a failure it authored (its
// error detail) to the cause, so the call's one event carries it.
func withHostDetail(f *tools.Failure, detail string) *tools.Failure {
	if f != nil && detail != "" {
		f.Cause.Chain = append(f.Cause.Chain, detail)
	}
	return f
}

// recordAudit puts the host audit's call id, delivery and outcome on the
// call's unit event, so a WebMCP call is traced by its one event.
func recordAudit(unit *diag.Unit, audit webmcp.Audit) {
	unit.Set("webmcp_call_id", audit.CallID)
	unit.Set("webmcp_delivery", string(audit.Delivery))
	unit.Set("webmcp_outcome", string(audit.Outcome))
}
