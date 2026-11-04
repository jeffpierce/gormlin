package webmcp

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const cancelPostTimeout = 5 * time.Second

// dispatch posts the call, waits for its end and builds the call's audit block.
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

	ia := w.stats
	var out CallResult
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
		s.logSettled(c, f.Audit, resultBytes, "")
		return CallResult{}, f
	}
	var auditErr *seam.WebMCPError
	if audit.Code != "" {
		auditErr = &audit
	}
	out.Audit = auditFor(c, &consent, out.Outcome, auditErr, ia, started)
	s.logSettled(c, out.Audit, resultBytes, pageErrName)
	return out, nil
}

// logSettled is the receipt for how a dispatched call ended.
func (s *Service) logSettled(c *call, a Audit, resultBytes int, pageErrName string) {
	s.log.Info("webmcp.call.settled", "receipt", true, "operation_id", c.caller.OperationID, "call_id", c.id,
		"origin", a.Origin, "tool", a.Tool, "outcome", string(a.Outcome), "code", string(a.Code), "cause", a.Cause,
		"consent_decision", string(a.Consent.Decision), "consent_source", string(a.Consent.Source),
		"elapsed_ms", a.ElapsedMS, "result_bytes", resultBytes,
		"interactions", a.Interactions.Count, "declined", a.Interactions.Declined, "page_error_name", pageErrName)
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
	postLog := s.log.Warn
	if pe.Code == seam.WebMCPPostRendererGone || pe.Code == seam.WebMCPPostClosed {
		// The tab or renderer went away under the call: normal lifecycle, reported to the caller.
		postLog = s.log.Info
	}
	postLog("webmcp.post.failed", "receipt", pe.Code == seam.WebMCPPostRendererGone || pe.Code == seam.WebMCPPostClosed,
		"call_id", c.id, "handle", c.handle, "context_id", target.ContextID, "cause", pe.Code, "effect", "call_failed")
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
		s.log.Warn("webmcp.call.cancel_unsent", "effect", "page_may_keep_running_the_call", "call_id", c.id, "cause", werr.Cause)
	}
}
