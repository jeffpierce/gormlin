package webmcp

import (
	"github.com/jeffpierce/gormlin/internal/seam"
)

// PageMessage admits one page-to-host message into the bounded inbound queue.
// It runs on the CEF UI thread and never blocks.
func (s *Service) PageMessage(msg seam.WebMCPPageMessage) {
	s.mu.Lock()
	if s.permanentQuiescentLocked() {
		s.mu.Unlock()
		return
	}
	cause := s.admitLocked(msg)
	s.mu.Unlock()
	if cause == "late_result" {
		// No matching live/retained reservation remains for this context.
		s.log.Info("webmcp.inbound.dropped", "receipt", true, "handle", msg.Handle, "type", msg.Type, "cause", cause)
		return
	}
	if cause != "" {
		s.log.Warn("webmcp.inbound.dropped", "effect", "page_message_ignored", "handle", msg.Handle, "type", msg.Type, "cause", cause)
		return
	}
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// admitLocked decides where msg goes and returns the cause when it is dropped.
func (s *Service) admitLocked(msg seam.WebMCPPageMessage) string {
	// A reversible close still observes registry changes, so Stay/Resume cannot
	// resurrect a stale tool snapshot. Only permanent lifetime retirement drops
	// new registry traffic; existing call outcomes retain their bounded owner.
	if s.stopped && msg.Type != seam.WebMCPMsgResult && msg.Type != seam.WebMCPMsgNavigating && msg.Type != seam.WebMCPMsgInteraction {
		return "service_closing"
	}
	switch msg.Type {
	case seam.WebMCPMsgTools:
		if _, held := s.slots[msg.Handle]; !held && len(s.slots) >= maxTabs {
			return "slots_full"
		}
		if previous, held := s.slots[msg.Handle]; held {
			s.completeIngressLocked(previous)
		}
		s.slots[msg.Handle] = s.inboundLocked(msg)
		return ""
	case seam.WebMCPMsgResult, seam.WebMCPMsgNavigating, seam.WebMCPMsgInteraction:
		c := s.byTab[msg.Handle]
		if c == nil || c.context != msg.Context || c.ingressSealed {
			return "late_result"
		}
	case seam.WebMCPMsgHello, seam.WebMCPMsgRejected:
	default:
		return "type_unsupported"
	}
	if len(s.queue) >= maxQueue || s.perTab[msg.Handle] >= maxQueuePerTab {
		s.degradeLocked(msg.Handle, msg.Context, "queue_full")
		return "queue_full"
	}
	s.queue = append(s.queue, s.inboundLocked(msg))
	s.perTab[msg.Handle]++
	return ""
}

// degradeLocked marks the tab's entry degraded when a message for its live
// context was lost, so its tool list can no longer be trusted.
func (s *Service) degradeLocked(handle int32, ctx seam.BrowserReadContext, cause string) {
	e := s.entries[handle]
	if e == nil || e.context != ctx || e.state == seam.WebMCPRegistryDegraded {
		return
	}
	s.log.Warn("webmcp.registry.updated", "effect", "page_tools_unavailable", "handle", handle, "context_id", ctx.ContextID, "transition", string(e.state)+"->degraded", "cause", cause)
	e.state, e.cause = seam.WebMCPRegistryDegraded, seam.WebMCPCauseDegraded
}

// Undeliverable ends the call a host-to-page body was addressed to.
func (s *Service) Undeliverable(handle int32, target seam.BrowserReadContext, callID, cause string) {
	s.mu.Lock()
	if s.permanentQuiescentLocked() {
		s.mu.Unlock()
		return
	}
	c := s.calls[callID]
	matching := c != nil && c.handle == handle && c.context == target
	if matching {
		s.terminateLocked(c, &target, fail(seam.CodeWebMCPContextGone, seam.WebMCPCauseUndeliverable+cleanName(cause, seam.WebMCPMaxCauseUnits-len(seam.WebMCPCauseUndeliverable)), ""))
	}
	s.mu.Unlock()
	if !matching {
		s.log.Debug("webmcp.call.late_result", "handle", handle, "call_id", callID, "cause", "undeliverable:"+cause)
		return
	}
	s.log.Warn("webmcp.call.undeliverable", "effect", "target_failure_observed", "handle", handle, "call_id", callID, "context_id", target.ContextID, "cause", cause)
}

// internalReleased is the queue's own message type for ContextReleased, so a
// release is applied after every page message that preceded it: a result or a
// navigating notice posted just before the document unloaded must win.
const internalReleased = "_context_released"

// ContextReleased clears the entry bound to a released context. A call that
// waits for its next document (after a declarative submit) survives it.
func (s *Service) ContextReleased(handle int32, target seam.BrowserReadContext) {
	s.mu.Lock()
	if s.permanentQuiescentLocked() {
		s.mu.Unlock()
		return
	}
	if len(s.queue) >= 2*maxQueue {
		s.releaseLocked(handle, target)
		s.mu.Unlock()
		s.changedBecause("context_released_queue_full", handle)
		return
	}
	s.queue = append(s.queue, s.inboundLocked(seam.WebMCPPageMessage{Handle: handle, Context: target, Type: internalReleased}))
	s.perTab[handle]++
	s.mu.Unlock()
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *Service) releaseLocked(handle int32, target seam.BrowserReadContext) {
	e := s.entries[handle]
	if e == nil || e.context != target {
		return
	}
	s.clearLocked(e, seam.WebMCPCauseNotInstalled, seam.WebMCPCauseContextReleased)
}

// RendererGone clears the tab's entry: its renderer died and every call on it
// can never settle. The join calls it from the renderer-gone event.
func (s *Service) RendererGone(handle int32) {
	s.mu.Lock()
	if s.permanentQuiescentLocked() {
		s.mu.Unlock()
		return
	}
	moved := false
	if e := s.entries[handle]; e != nil {
		s.clearLocked(e, seam.WebMCPCauseRendererGone, seam.WebMCPCauseRendererGone)
		moved = true
	}
	if c := s.byTab[handle]; c != nil {
		s.terminateLocked(c, nil, fail(seam.CodeWebMCPContextGone, seam.WebMCPCauseRendererGone, ""))
		moved = true
	}
	s.mu.Unlock()
	if moved {
		s.changedBecause(seam.WebMCPCauseRendererGone, handle)
	}
}

// TabClosed forgets the tab. The join calls it when a tab closes.
func (s *Service) TabClosed(handle int32) {
	s.mu.Lock()
	s.closeRevision++
	if s.permanentQuiescentLocked() {
		s.mu.Unlock()
		return
	}
	moved := false
	if e := s.entries[handle]; e != nil {
		s.clearLocked(e, "", seam.WebMCPCauseTabClosed)
		delete(s.entries, handle)
		moved = true
	}
	if previous, held := s.slots[handle]; held {
		s.completeIngressLocked(previous)
		delete(s.slots, handle)
		moved = true
	}
	if c := s.byTab[handle]; c != nil {
		s.terminateLocked(c, nil, fail(seam.CodeWebMCPContextGone, seam.WebMCPCauseTabClosed, ""))
		moved = true
	}
	s.mu.Unlock()
	if moved {
		s.changedBecause(seam.WebMCPCauseTabClosed, handle)
	}
}

// Final stop still accepts settlement while an exact reservation exists. Once
// none remains, native callbacks do not refill a dead worker or log through
// dependencies that composition may dispose after the actual producer join.
func (s *Service) permanentQuiescentLocked() bool { return s.stopped && len(s.calls) == 0 }

// clearLocked empties the entry (state none with entryCause) and fails the
// call bound to its context with callCause. A context release retains the
// navigation-survival exception until its admitted prefix has been applied.
func (s *Service) clearLocked(e *entry, entryCause, callCause string) {
	s.log.Info("webmcp.registry.cleared", "handle", e.handle, "context_id", e.context.ContextID, "cause", callCause, "tools", len(e.tools))
	e.state, e.cause, e.tools, e.seq = seam.WebMCPRegistryNone, entryCause, nil, 0
	c := s.byTab[e.handle]
	if c == nil || c.context != e.context {
		return
	}
	err := fail(seam.CodeWebMCPContextGone, callCause, "")
	if callCause == seam.WebMCPCauseContextReleased {
		s.terminateReleasedLocked(c, e.context, err)
		return
	}
	s.terminateLocked(c, nil, err)
}

// InteractionOpen reports whether a page on this tab is waiting for the
// operator in the Browser (options.requestUserInteraction). The join's browser
// mutation admission refuses other mutations on the tab with ERR-TOOL-DENIED
// cause webmcp_user_interaction_open while it is true.
func (s *Service) InteractionOpen(handle int32) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.byTab[handle]
	return c != nil && c.open != nil
}

// OperatorPromptOpen is true while a consent prompt or a page interaction waits
// for the operator, on any tab.
func (s *Service) OperatorPromptOpen() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.consents) > 0 || len(s.opens) > 0
}
