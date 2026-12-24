package webmcp

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// waitState is the call goroutine's own bookkeeping while it waits. The wait
// has no time limit: it ends on the page's result, a page or lifecycle failure,
// or the stop of the agent's operation.
type waitState struct {
	open     *openInteraction
	openedAt time.Time
	asked    int // interactions opened so far on this call
	stats    interactionStats
	nextURL  string // the document that answers a navigating call
}

// awaitResult is the page's final word on a call.
type awaitResult struct {
	result   seam.WebMCPPageResult
	document *DocumentResponse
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
		s.log.Info("webmcp.call.navigating", "call_id", c.id, "handle", c.handle, "wait", "until the next document answers or the call is stopped")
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
	tab, ok := s.cfg.Tabs.Lookup(c.handle)
	// The tab can show another local page by now, which nobody decided about.
	if _, local, _ := tools.FileURLPath(tab.URL); ok && (!local || tab.URL == nextURL) {
		doc.Title, _ = clipUnits(tab.Title, maxPageTitle)
	}
	return doc
}

// mayReadAnswer decides about the page a call went to, which nobody had seen
// when the call was decided. It runs on the call's goroutine, so it can ask.
func mayReadAnswer(ctx context.Context, url string) bool {
	path, local, err := tools.FileURLPath(url)
	return !local || err == nil && tools.CheckProjectRead(ctx, "webmcp", "webmcp_call", path) == nil && tools.AdmitLocalReads(ctx, path) == nil
}

// onNextDocument handles the hello of the document a submit navigated to: ask
// it for its response, or finish when it cannot answer or the agent may not
// read it: what the call did stands, and only the page's text is left out.
func (s *Service) onNextDocument(ctx context.Context, c *call, w *waitState, ev callEvent) (awaitResult, bool, *seam.WebMCPError) {
	if !mayReadAnswer(c.postCtx, ev.nextURL) {
		c.resultObserved, c.delivery = true, seam.WebMCPDeliveryDispatched
		s.progress(c)
		r := seam.WebMCPPageResult{CallID: c.id, OK: true, Declarative: seam.WebMCPDeclarativeDocument}
		return awaitResult{result: r, document: &DocumentResponse{Cause: "local_file_rule"}}, true, nil
	}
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
