package webmcp

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// dispatch posts the call, waits for its end and builds the call's audit block.
func (s *Service) dispatch(ctx context.Context, c *call, consent consentResult, started time.Time) (CallResult, error) {
	p := c.prepared
	s.setPhase(c, phaseExecuting)
	w := &waitState{remaining: executeWait}
	postStart := time.Now()
	c.deadline = postStart.Add(executeWait)
	// Publish uncertainty before entering the port: Stop must not snapshot a
	// false no-effect claim while native dispatch is running.
	c.delivery = seam.WebMCPDeliveryUncertain
	s.progress(c)
	delivery, receipt, werr := s.postBody(c.postCtx, c, p.context, seam.WebMCPHostExecute{
		Type: seam.WebMCPMsgExecute, CallID: c.id, Name: p.tool.tool.Name, Input: p.input})
	c.delivery, c.executePost = delivery, receipt
	s.progress(c)
	s.log.Info("webmcp.call.dispatched", "receipt", true, "operation_id", c.caller.OperationID, "call_id", c.id,
		"post_ms", time.Since(postStart).Milliseconds(), "delivery", delivery, "effect_uncertain", delivery != seam.WebMCPDeliveryNotStarted)
	var res awaitResult
	if werr == nil || delivery == seam.WebMCPDeliveryUncertain {
		w.remaining = time.Until(c.deadline)
		if w.remaining < time.Millisecond {
			w.remaining = time.Millisecond
		}
		w.startExec()
		res, werr = s.await(ctx, c, w)
		c.deadline = w.retirementDeadline()
		w.stopTimers()
		s.closeOpenInteraction(c, w)
	} else if ctx.Err() != nil {
		werr = fail(seam.CodeWebMCPCancelled, seam.WebMCPCauseOperationCancelled, "")
	}
	ia := w.stats
	out := CallResult{Delivery: c.delivery}
	var pageErrName string
	resultBytes := 0
	audit := seam.WebMCPError{}
	if werr == nil && res.result.Error != nil {
		werr = pageErrorFailure(res.result.Error) // the polyfill's own failures are host failures
	}
	switch {
	case werr != nil:
	case res.result.Error != nil:
		out.Outcome, out.PageError = seam.WebMCPOutcomePageError, res.result.Error
		audit = seam.WebMCPError{Code: seam.CodeWebMCPPageError, Cause: seam.WebMCPCausePageError}
		pageErrName = cleanName(res.result.Error.Name, seam.WebMCPMaxErrorNameUnits)
	default:
		out.Outcome, out.Declarative, out.Document = seam.WebMCPOutcomeOK, res.result.Declarative, res.document
		if res.result.Declarative == seam.WebMCPDeclarativeAwaitingSubmit {
			out.Outcome = seam.WebMCPOutcomeAwaitingUserSubmit
		}
		if res.document == nil {
			out.Value = res.result.Value
		}
		resultBytes = len(res.result.Value)
		if res.document != nil {
			resultBytes = len(res.document.JSONLD)
		}
	}
	if werr != nil {
		f := failure(c, &consent, werr, ia, started)
		if c.prepared.progress != nil {
			c.prepared.progress(f.Audit)
		}
		s.logSettled(c, f.Audit, resultBytes, "")
		return CallResult{}, f
	}
	var auditErr *seam.WebMCPError
	if audit.Code != "" {
		auditErr = &audit
	}
	out.Audit = auditFor(c, &consent, out.Outcome, auditErr, ia, started)
	if c.prepared.progress != nil {
		c.prepared.progress(out.Audit)
	}
	s.logSettled(c, out.Audit, resultBytes, pageErrName)
	return out, nil
}

// logSettled is the receipt for how a dispatched call ended.
func (s *Service) logSettled(c *call, a Audit, resultBytes int, pageErrName string) {
	s.log.Info("webmcp.call.settled", "receipt", true, "operation_id", c.caller.OperationID, "call_id", c.id,
		"delivery", a.Delivery, "effect_uncertain", a.EffectUncertain, "settlement_observed", a.SettlementObserved,
		"origin", a.Origin, "tool", a.Tool, "outcome", string(a.Outcome), "code", string(a.Code), "cause", a.Cause,
		"consent_decision", string(a.Consent.Decision), "consent_source", string(a.Consent.Source),
		"elapsed_ms", a.ElapsedMS, "result_bytes", resultBytes,
		"interactions", a.Interactions.Count, "declined", a.Interactions.Declined, "page_error_name", pageErrName)
}
