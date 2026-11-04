package webmcp

import (
	"github.com/jeffpierce/gormlin/internal/seam"
)

// PageMessage admits one page-to-host message into the bounded inbound queue.
// It runs on the CEF UI thread and never blocks.
func (s *Service) PageMessage(msg seam.WebMCPPageMessage) {
	s.mu.Lock()
	cause := s.admitLocked(msg)
	s.mu.Unlock()
	if cause == "late_result" {
		// The call already ended (timeout, stop, navigation); its answer is moot.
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
	switch msg.Type {
	case seam.WebMCPMsgTools:
		if _, held := s.slots[msg.Handle]; !held && len(s.slots) >= maxTabs {
			return "slots_full"
		}
		s.slots[msg.Handle] = msg
		return ""
	case seam.WebMCPMsgResult, seam.WebMCPMsgNavigating, seam.WebMCPMsgInteraction:
		c := s.byTab[msg.Handle]
		if c == nil || c.context != msg.Context {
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
	s.queue = append(s.queue, msg)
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
	c := s.calls[callID]
	s.mu.Unlock()
	if c == nil {
		s.log.Debug("webmcp.call.late_result", "handle", handle, "call_id", callID, "cause", "undeliverable:"+cause)
		return
	}
	s.log.Warn("webmcp.call.undeliverable", "effect", "call_failed", "handle", handle, "call_id", callID, "context_id", target.ContextID, "cause", cause)
	c.terminate(fail(seam.CodeWebMCPContextGone, seam.WebMCPCauseUndeliverable+cleanName(cause, seam.WebMCPMaxCauseUnits-len(seam.WebMCPCauseUndeliverable)), ""))
}

// internalReleased is the queue's own message type for ContextReleased, so a
// release is applied after every page message that preceded it: a result or a
// navigating notice posted just before the document unloaded must win.
const internalReleased = "_context_released"

// ContextReleased clears the entry bound to a released context. A call that
// waits for its next document (after a declarative submit) survives it.
func (s *Service) ContextReleased(handle int32, target seam.BrowserReadContext) {
	s.mu.Lock()
	if len(s.queue) >= 2*maxQueue {
		s.releaseLocked(handle, target)
		s.mu.Unlock()
		return
	}
	s.queue = append(s.queue, seam.WebMCPPageMessage{Handle: handle, Context: target, Type: internalReleased})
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
	if e := s.entries[handle]; e != nil {
		s.clearLocked(e, seam.WebMCPCauseRendererGone, seam.WebMCPCauseRendererGone)
	}
	if c := s.byTab[handle]; c != nil {
		c.terminate(fail(seam.CodeWebMCPContextGone, seam.WebMCPCauseRendererGone, ""))
	}
	s.mu.Unlock()
}

// TabClosed forgets the tab. The join calls it when a tab closes.
func (s *Service) TabClosed(handle int32) {
	s.mu.Lock()
	if e := s.entries[handle]; e != nil {
		s.clearLocked(e, "", seam.WebMCPCauseTabClosed)
		delete(s.entries, handle)
	}
	delete(s.slots, handle)
	if c := s.byTab[handle]; c != nil {
		c.terminate(fail(seam.CodeWebMCPContextGone, seam.WebMCPCauseTabClosed, ""))
	}
	s.mu.Unlock()
}

// clearLocked empties the entry (state none with entryCause) and fails the
// call bound to its context with callCause, except a call waiting for its next
// document.
func (s *Service) clearLocked(e *entry, entryCause, callCause string) {
	s.log.Info("webmcp.registry.cleared", "handle", e.handle, "context_id", e.context.ContextID, "cause", callCause, "tools", len(e.tools))
	e.state, e.cause, e.tools, e.seq = seam.WebMCPRegistryNone, entryCause, nil, 0
	c := s.byTab[e.handle]
	if c == nil || c.context != e.context || c.phase == phaseNavigating {
		return
	}
	c.terminate(fail(seam.CodeWebMCPContextGone, callCause, ""))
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
