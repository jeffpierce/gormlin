package webmcp

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Execute runs a prepared call: it reserves the tab's one call slot, settles
// consent, posts the call to the page and
// waits for the result. A host-authored failure is a *CallFailure (it unwraps to the *seam.WebMCPError); a page
// that threw is a CallResult with Outcome page_error.
func (s *Service) Execute(ctx context.Context, p Prepared) (CallResult, error) {
	started := time.Now()
	postCtx, stopPosts := context.WithCancel(ctx)
	c := &call{
		postCtx: postCtx, stopPosts: stopPosts, started: started, delivery: seam.WebMCPDeliveryNotStarted,
		id: "wmc-" + string(seam.NewOpaqueID()), handle: p.handle, caller: p.caller, prepared: p,
		context: p.context, phase: phaseAdmitted,
		events: make(chan callEvent, maxCallEvents), term: make(chan *seam.WebMCPError, 1),
	}
	if werr := s.admit(c); werr != nil {
		stopPosts()
		return CallResult{}, s.refuse(c, nil, werr, started)
	}
	defer s.finishCall(c)
	s.progress(c)
	s.mu.Lock()
	pending := len(s.calls)
	s.mu.Unlock()
	s.log.Info("webmcp.call.admitted", "receipt", true, "operation_id", c.caller.OperationID, "tool_call_id", c.caller.ToolCallID,
		"call_id", c.id, "handle", c.handle, "context_id", p.context.ContextID, "origin", privateLogField(p.private, p.origin),
		"tool_digest", p.tool.digest, "kind", string(p.tool.tool.Kind), "input_bytes", len(p.input), "pending_calls", pending)

	consent, werr := s.decideConsent(ctx, c)
	c.consent = &consent
	if werr == nil {
		werr = s.checkLive(c)
	}
	if werr != nil {
		return CallResult{}, s.refuse(c, &consent, werr, started)
	}
	// Consent can have waited: the page's file or its rule may have changed.
	if err := checkPage(ctx, p.frameURL); err != nil {
		s.log.Info("webmcp.call.refused", "receipt", true, "operation_id", c.caller.OperationID, "call_id", c.id,
			"delivery", seam.WebMCPDeliveryNotStarted, "effect_uncertain", false,
			"cause", "page_check_failed", "elapsed_ms", time.Since(started).Milliseconds())
		return CallResult{}, err
	}
	return s.dispatch(ctx, c, consent, started)
}

// refuse logs a call that never dispatched and returns it with its audit block.
func (s *Service) refuse(c *call, consent *consentResult, werr *seam.WebMCPError, started time.Time) *CallFailure {
	s.log.Info("webmcp.call.refused", "receipt", true, "operation_id", c.caller.OperationID, "call_id", c.id,
		"delivery", seam.WebMCPDeliveryNotStarted, "effect_uncertain", false,
		"code", string(werr.Code), "cause", werr.Cause, "elapsed_ms", time.Since(started).Milliseconds())
	return failure(c, consent, werr, interactionStats{}, started)
}

// admit reserves the tab's call slot after checking the context is still the
// one the call was prepared against.
func (s *Service) admit(c *call) *seam.WebMCPError {
	s.mu.Lock()
	defer s.mu.Unlock()
	if werr := s.liveLocked(c); werr != nil {
		return werr
	}
	if s.byTab[c.handle] != nil {
		return fail(seam.CodeWebMCPBusy, seam.WebMCPCauseCallInFlight, "")
	}
	if len(s.calls) >= maxCallsHost {
		return fail(seam.CodeWebMCPBusy, seam.WebMCPCauseCallsFull, "")
	}
	s.calls[c.id], s.byTab[c.handle] = c, c
	return nil
}

// checkLive re-checks the call's context and tool after consent, which can
// have waited two minutes.
func (s *Service) checkLive(c *call) *seam.WebMCPError {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.liveLocked(c)
}

func (s *Service) liveLocked(c *call) *seam.WebMCPError {
	if s.closing || s.lifetime.Err() != nil {
		return failClosing()
	}
	if c.postCtx.Err() != nil {
		return fail(seam.CodeWebMCPCancelled, seam.WebMCPCauseOperationCancelled, "")
	}
	p := c.prepared
	e := s.entries[c.handle]
	if e == nil || e.context != p.context {
		return fail(seam.CodeWebMCPStaleContext, seam.WebMCPCauseContextReplaced, "")
	}
	if cause := e.unavailableCause(); cause != "" {
		return fail(seam.CodeWebMCPUnavailable, cause, "")
	}
	rec := e.find(p.tool.tool.Name)
	if rec == nil {
		return fail(seam.CodeWebMCPUnknownTool, seam.WebMCPCauseNotRegistered, "the tool is no longer registered")
	}
	if rec.digest != p.tool.digest {
		return fail(seam.CodeWebMCPStaleContext, seam.WebMCPCauseContextReplaced, "the page changed the tool")
	}
	return nil
}

// release frees the call's slot and any interaction it left open.
func (s *Service) release(c *call) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.calls, c.id)
	if s.byTab[c.handle] == c {
		delete(s.byTab, c.handle)
	}
	if c.open != nil {
		delete(s.opens, c.open.view.InteractionID)
		c.open = nil
	}
	close(s.callsChanged)
	s.callsChanged = make(chan struct{})
}

func (s *Service) setPhase(c *call, phase callPhase) {
	s.mu.Lock()
	c.phase = phase
	s.mu.Unlock()
}
