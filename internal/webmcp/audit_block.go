package webmcp

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const maxAuditTool = 64

// Audit is the host-authored audit block of one call. It rides on every call
// result the agent receives (success, page error and every host refusal) and
// is written to the transcript by the normal tool path, so the transcript is
// the audit. Origin comes from native evidence, Tool is the sanitized name the
// agent asked for, Code and Cause are from the contract lists. It never holds
// an input, a result, a page error message or a URL; page text stays inside the
// tool family's untrusted frame.
type Audit struct {
	CallID             string                  `json:"call_id"`
	Delivery           seam.WebMCPDelivery     `json:"delivery"`
	EffectUncertain    bool                    `json:"effect_uncertain"`
	SettlementObserved bool                    `json:"settlement_observed"`
	Origin             string                  `json:"origin"`
	Tool               string                  `json:"tool"`
	ToolKind           seam.WebMCPToolKind     `json:"tool_kind"`
	ToolDigest         string                  `json:"tool_digest"`
	Consent            ConsentSummary          `json:"consent"`
	Outcome            seam.WebMCPOutcome      `json:"outcome"`
	Code               seam.Code               `json:"code,omitempty"`
	Cause              string                  `json:"cause,omitempty"`
	Interactions       CallSummaryInteractions `json:"interactions"`
	ElapsedMS          int64                   `json:"elapsed_ms"`
}

// CallFailure is a host-authored refusal or failure of a call that resolved to
// a tool. Err is the typed error; Audit is the block the agent's result shows.
type CallFailure struct {
	Err   *seam.WebMCPError
	Audit Audit
}

func (f *CallFailure) Error() string { return f.Err.Error() }
func (f *CallFailure) Unwrap() error { return f.Err }

// interactionStats sums a call's requestUserInteraction use.
type interactionStats struct {
	Count    int
	Declined int
	TotalMS  int64
}

// auditFor builds the block for a call. consent is nil when none was asked.
func auditFor(c *call, consent *consentResult, outcome seam.WebMCPOutcome, werr *seam.WebMCPError, ia interactionStats, started time.Time) Audit {
	p := c.prepared
	a := Audit{
		CallID: c.id, Delivery: c.delivery, EffectUncertain: c.delivery != seam.WebMCPDeliveryNotStarted && !c.resultObserved, SettlementObserved: c.resultObserved,
		Origin: p.origin, Tool: cleanName(p.tool.tool.Name, maxAuditTool), ToolKind: p.tool.tool.Kind, ToolDigest: p.tool.digest,
		Consent:      ConsentSummary{Source: seam.WebMCPConsentNone},
		Outcome:      outcome,
		Interactions: CallSummaryInteractions{Count: ia.Count, Declined: ia.Declined},
		ElapsedMS:    time.Since(started).Milliseconds(),
	}
	if consent != nil && consent.source != "" {
		a.Consent = ConsentSummary{Decision: consent.decision, Source: consent.source}
	}
	if werr != nil {
		a.Code, a.Cause = werr.Code, werr.Cause
	}
	return a
}

// failure wraps werr with the call's audit block.
func failure(c *call, consent *consentResult, werr *seam.WebMCPError, ia interactionStats, started time.Time) *CallFailure {
	copy := *werr
	copy.Delivery, copy.EffectUncertain = c.delivery, c.delivery != seam.WebMCPDeliveryNotStarted && !c.resultObserved
	outcome := outcomeOf(copy.Code)
	if copy.EffectUncertain && outcome == seam.WebMCPOutcomeRefused {
		outcome = seam.WebMCPOutcomeEffectUncertain
	}
	return &CallFailure{Err: &copy, Audit: auditFor(c, consent, outcome, &copy, ia, started)}
}

func (s *Service) progress(c *call) {
	if c.prepared.progress != nil {
		c.prepared.progress(auditFor(c, c.consent, seam.WebMCPOutcomeCancelled,
			fail(seam.CodeWebMCPCancelled, seam.WebMCPCauseOperationCancelled, ""), interactionStats{}, c.started))
	}
}
