package webmcp

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const cancelPostTimeout = 5 * time.Second

// dispatch posts the call, waits for its end and writes the settled audit line.
func (s *Service) dispatch(ctx context.Context, c *call, consent consentResult, started time.Time) (CallResult, error) {
	p := c.prepared
	s.setPhase(c, phaseExecuting)
	w := &waitState{remaining: executeWait}
	postStart := time.Now()
	werr := s.post(ctx, c, c.context, seam.WebMCPHostExecute{
		Type: seam.WebMCPMsgExecute, CallID: c.id, Name: p.tool.tool.Name, Input: p.input})
	if werr != nil && ctx.Err() != nil {
		werr = fail(seam.CodeWebMCPCancelled, seam.WebMCPCauseOperationCancelled, "")
	}
	s.log.Info("webmcp.call.dispatched", "receipt", true, "operation_id", c.caller.OperationID, "call_id", c.id,
		"post_ms", time.Since(postStart).Milliseconds(), "posted", werr == nil)
	var res awaitResult
	if werr == nil {
		w.startExec()
		res, werr = s.await(ctx, c, w)
		w.stopTimers()
		s.closeOpenInteraction(c, w)
	}

	st := settlement{interactions: w.stats, elapsed: time.Since(started)}
	out := CallResult{Tool: cleanName(p.tool.tool.Name, maxAuditTool), Origin: p.origin, AuditID: c.auditID,
		Consent:      ConsentSummary{Decision: consent.decision, Source: consent.source},
		Interactions: CallSummaryInteractions{Count: w.stats.Count, Declined: w.stats.Declined}, ElapsedMS: st.elapsed.Milliseconds()}
	if werr == nil && res.result.Error != nil {
		if mapped := pageErrorFailure(res.result.Error); mapped != nil {
			werr = mapped
		}
	}
	switch {
	case werr != nil:
		st.outcome, st.err = outcomeOf(werr.Code), werr
	case res.result.Error != nil:
		out.Outcome, out.PageError = seam.WebMCPOutcomePageError, res.result.Error
		st.outcome = seam.WebMCPOutcomePageError
		st.err = fail(seam.CodeWebMCPPageError, seam.WebMCPCausePageError, "")
		st.pageErrorName = cleanName(res.result.Error.Name, seam.WebMCPMaxErrorNameUnits)
	default:
		out.Outcome, out.Declarative, out.Document = seam.WebMCPOutcomeOK, res.result.Declarative, res.document
		if res.result.Declarative == seam.WebMCPDeclarativeAwaitingSubmit {
			out.Outcome = seam.WebMCPOutcomeAwaitingUserSubmit
		}
		if res.document == nil {
			out.Value = res.result.Value
		}
		st.outcome = out.Outcome
		st.resultBytes, st.resultSHA = len(res.result.Value), sha256Hex(res.result.Value)
		if res.document != nil {
			st.resultBytes, st.resultSHA = len(res.document.JSONLD), sha256Hex(res.document.JSONLD)
		}
	}
	s.auditSettled(c, consent, st)
	s.log.Info("webmcp.call.settled", "receipt", true, "operation_id", c.caller.OperationID, "call_id", c.id,
		"outcome", string(st.outcome), "cause", causeOf(st.err), "elapsed_ms", st.elapsed.Milliseconds(),
		"result_bytes", st.resultBytes, "page_error_name", st.pageErrorName)
	if werr != nil {
		return CallResult{}, werr
	}
	return out, nil
}

func causeOf(werr *seam.WebMCPError) string {
	if werr == nil {
		return ""
	}
	return werr.Cause
}

// post sends one host-to-page body to target. Post failures map to the codes
// the contract names.
func (s *Service) post(ctx context.Context, c *call, target seam.BrowserReadContext, body any) *seam.WebMCPError {
	raw, err := marshalPlain(body)
	if err != nil {
		s.log.Error("webmcp.post.encode_failed", "call_id", c.id, "cause", err.Error())
		return fail(seam.CodeWebMCPUnavailable, seam.WebMCPCausePostFailed+seam.WebMCPPostInvalidRequest, "")
	}
	if units(string(raw)) > seam.WebMCPMaxHostBodyUnits {
		return fail(seam.CodeWebMCPUnavailable, seam.WebMCPCausePostFailed+seam.WebMCPPostBodyTooLarge, "")
	}
	err = s.cfg.Pages.Post(ctx, c.handle, target, c.id, string(raw))
	if err == nil {
		return nil
	}
	var pe *seam.WebMCPPostError
	if !errors.As(err, &pe) {
		s.log.Error("webmcp.post.failed", "call_id", c.id, "cause", "port returned a non-post error: "+err.Error())
		return fail(seam.CodeWebMCPUnavailable, seam.WebMCPCausePostFailed+seam.WebMCPPostUnavailable, "")
	}
	s.log.Warn("webmcp.post.failed", "call_id", c.id, "handle", c.handle, "context_id", target.ContextID, "cause", pe.Code)
	switch pe.Code {
	case seam.WebMCPPostRendererGone:
		return fail(seam.CodeWebMCPContextGone, seam.WebMCPCauseRendererGone, "")
	case seam.WebMCPPostClosed:
		return fail(seam.CodeWebMCPContextGone, seam.WebMCPCauseTabClosed, "")
	}
	return fail(seam.CodeWebMCPUnavailable, seam.WebMCPCausePostFailed+cleanName(pe.Code, 32), "")
}

// cancelPage tells the page to abort the call. It is best effort and says so in
// the log when it fails: the call is already over on the host.
func (s *Service) cancelPage(c *call, cause string) {
	s.mu.Lock()
	target := c.context
	s.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), cancelPostTimeout)
	defer cancel()
	if werr := s.post(ctx, c, target, seam.WebMCPHostCancel{Type: seam.WebMCPMsgCancel, CallID: c.id, Cause: cause}); werr != nil {
		s.log.Warn("webmcp.call.cancel_unsent", "call_id", c.id, "cause", werr.Cause)
	}
}
