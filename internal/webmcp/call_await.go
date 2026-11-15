package webmcp

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// waitState is the call goroutine's own bookkeeping while it waits.
type waitState struct {
	remaining time.Duration // execute time left; the timer is paused while an interaction is open
	runStart  time.Time
	exec      *time.Timer
	nav       *time.Timer
	navStart  time.Time
	inter     *time.Timer
	open      *openInteraction
	openedAt  time.Time
	asked     int // interactions opened so far on this call
	stats     interactionStats
	nextURL   string // the document that answers a navigating call
}

// awaitResult is the page's final word on a call.
type awaitResult struct {
	result   seam.WebMCPPageResult
	document *DocumentResponse
}

func timerChan(t *time.Timer) <-chan time.Time {
	if t == nil {
		return nil
	}
	return t.C
}

func (w *waitState) startExec() {
	w.runStart = time.Now()
	w.exec = time.NewTimer(w.remaining)
}

// pauseExec stops the execute timer, keeping what is left of it.
func (w *waitState) pauseExec() {
	if w.exec == nil {
		return
	}
	w.exec.Stop()
	w.exec = nil
	w.remaining -= time.Since(w.runStart)
}

func (w *waitState) resumeExec() {
	if w.nav != nil || w.exec != nil {
		return
	}
	if w.remaining < time.Millisecond {
		w.remaining = time.Millisecond
	}
	w.startExec()
}

func (w *waitState) stopTimers() {
	for _, t := range []*time.Timer{w.exec, w.nav, w.inter} {
		if t != nil {
			t.Stop()
		}
	}
}

// await waits for the call's result, handling every page message that comes
// first: interaction requests, a declarative navigation and its next document.
func (s *Service) await(ctx context.Context, c *call, w *waitState) (awaitResult, *seam.WebMCPError) {
	for {
		postChanged, postErr := s.reconcileExecute(c)
		if postErr != nil {
			if res, ok := s.queuedResult(c, w); ok {
				return res, nil
			}
			return awaitResult{}, postErr
		}
		select {
		case <-postChanged:
			continue
		case ev := <-c.events:
			res, done, werr := s.onEvent(ctx, c, w, ev)
			if werr != nil || done {
				return res, werr
			}
		case werr := <-c.term:
			// A result that reached us before the context went away still counts.
			if res, ok := s.queuedResult(c, w); ok {
				return res, nil
			}
			c.contextGone = werr.Code == seam.CodeWebMCPContextGone
			return awaitResult{}, werr
		case <-ctx.Done():
			if res, ok := s.queuedResult(c, w); ok {
				return res, nil
			}
			c.cancelCause = seam.WebMCPCancelOperation
			return awaitResult{}, fail(seam.CodeWebMCPCancelled, seam.WebMCPCauseOperationCancelled, "")
		case <-timerChan(w.exec):
			c.cancelCause = seam.WebMCPCancelDeadline
			return awaitResult{}, fail(seam.CodeWebMCPTimeout, seam.WebMCPCauseExecuteDeadline, "")
		case <-timerChan(w.nav):
			c.cancelCause = seam.WebMCPCancelNavigation
			return awaitResult{}, fail(seam.CodeWebMCPTimeout, seam.WebMCPCauseNavigationDeadline, "")
		case <-timerChan(w.inter):
			w.inter = nil
			if werr := s.declineInteraction(ctx, c, w, seam.WebMCPInteractionTimeout); werr != nil {
				return awaitResult{}, werr
			}
		}
	}
}

// queuedResult looks through the events already delivered for the call's result.
func (s *Service) queuedResult(c *call, w *waitState) (awaitResult, bool) {
	for {
		select {
		case ev := <-c.events:
			if ev.kind == evResult {
				return s.finishResult(c, w, ev.result), true
			}
		default:
			return awaitResult{}, false
		}
	}
}

// onEvent applies one page message. done is true when it carried the result.
func (s *Service) onEvent(ctx context.Context, c *call, w *waitState, ev callEvent) (res awaitResult, done bool, werr *seam.WebMCPError) {
	switch ev.kind {
	case evResult:
		return s.finishResult(c, w, ev.result), true, nil
	case evNavigating:
		w.pauseExec()
		w.navStart = time.Now()
		w.nav = time.NewTimer(navigationWait)
		s.log.Info("webmcp.call.navigating", "call_id", c.id, "handle", c.handle)
	case evNextDocument:
		return s.onNextDocument(ctx, c, w, ev)
	case evInteraction:
		return awaitResult{}, false, s.handleInteraction(ctx, c, w, ev.interaction)
	case evOperatorDecline:
		if w.open != nil && w.open.view.InteractionID == ev.openID {
			return awaitResult{}, false, s.declineInteraction(ctx, c, w, seam.WebMCPInteractionOperator)
		}
	}
	return awaitResult{}, false, nil
}

// Keep late observation inside the current phase's existing bound. An open
// interaction can use its remaining interaction time and paused execute budget,
// but cancellation never grants another interaction or restarts execution.
func (w *waitState) retirementDeadline() time.Time {
	if w.nav != nil {
		return w.navStart.Add(navigationWait)
	}
	if w.open != nil {
		return w.openedAt.Add(interactionWait + w.remaining)
	}
	return w.runStart.Add(w.remaining)
}

// finishResult turns the page's result into the call's end. A document result
// is framed with the native evidence of the document that sent it.
func (s *Service) finishResult(c *call, w *waitState, r seam.WebMCPPageResult) awaitResult {
	c.resultObserved, c.delivery = true, seam.WebMCPDeliveryDispatched
	s.progress(c)
	if r.Declarative != seam.WebMCPDeclarativeDocument || !r.OK {
		return awaitResult{result: r}
	}
	doc := s.documentFor(c, w.nextURL, true, "")
	doc.JSONLD = r.Value
	return awaitResult{result: r, document: doc}
}

// documentFor describes the document after a declarative navigation from native
// evidence: its URL (path only) and the tab owner's title.
func (s *Service) documentFor(c *call, nextURL string, available bool, cause string) *DocumentResponse {
	origin, _ := originOf(nextURL)
	doc := &DocumentResponse{Origin: origin, Path: pagePath(nextURL), Available: available, Cause: cause}
	if tab, ok := s.cfg.Tabs.Lookup(c.handle); ok {
		doc.Title, _ = clipUnits(tab.Title, maxPageTitle)
	}
	return doc
}

// onNextDocument handles the hello of the document a submit navigated to: ask
// it for its response, or finish when it cannot answer.
func (s *Service) onNextDocument(ctx context.Context, c *call, w *waitState, ev callEvent) (awaitResult, bool, *seam.WebMCPError) {
	w.nextURL = ev.nextURL
	if ev.nextState != seam.WebMCPRegistryReady {
		c.resultObserved, c.delivery = true, seam.WebMCPDeliveryDispatched
		s.progress(c)
		doc := s.documentFor(c, ev.nextURL, false, ev.nextCause)
		r := seam.WebMCPPageResult{CallID: c.id, OK: true, Declarative: seam.WebMCPDeclarativeDocument}
		return awaitResult{result: r, document: doc}, true, nil
	}
	if werr := s.post(ctx, c, ev.nextContext, seam.WebMCPHostDocumentResponse{Type: seam.WebMCPMsgDocumentResponse, CallID: c.id}); werr != nil {
		return awaitResult{}, false, werr
	}
	s.log.Info("webmcp.call.document_requested", "call_id", c.id, "context_id", ev.nextContext.ContextID)
	return awaitResult{}, false, nil
}
