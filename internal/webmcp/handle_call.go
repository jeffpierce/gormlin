package webmcp

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var (
	errLateResult = errors.New("late_result")
	errCallPhase  = errors.New("call_phase_mismatch")
	errNotDeclare = errors.New("navigating_not_declarative")
)

// callForLocked finds the in-flight call a call-bound message belongs to: same
// tab, same context, same call_id.
func (s *Service) callForLocked(msg seam.WebMCPPageMessage, callID string) *call {
	c := s.byTab[msg.Handle]
	if c == nil || c.context != msg.Context || c.id != callID {
		return nil
	}
	return c
}

// deliverLocked hands an event to the call's goroutine. A full event channel
// means the page is flooding the call; the call fails rather than losing an
// event.
func (s *Service) deliverLocked(c *call, ev callEvent) {
	select {
	case c.events <- ev:
	default:
		s.log.Warn("webmcp.call.events_full", "effect", "call_terminated", "call_id", c.id, "handle", c.handle)
		s.terminateLocked(c, nil, fail(seam.CodeWebMCPUnavailable, seam.WebMCPCauseDegraded, "the page sent too many messages for one call"))
	}
}

func (s *Service) onResult(msg seam.WebMCPPageMessage) error {
	var body seam.WebMCPPageResult
	if err := decodeBody(msg.Body, &body); err != nil {
		return err
	}
	if err := validateResult(body); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.callForLocked(msg, body.CallID)
	if c == nil {
		s.log.Debug("webmcp.call.late_result", "handle", msg.Handle, "call_id", body.CallID)
		return errLateResult
	}
	document := body.Declarative == seam.WebMCPDeclarativeDocument
	// The next document answers with a document value, or with a plain error
	// result (it carries no declarative field) when its ld+json cannot be read.
	switch {
	case c.phase == phaseDocument && !document && body.OK:
		return errCallPhase
	case c.phase == phaseExecuting && document:
		return errCallPhase
	case c.phase != phaseExecuting && c.phase != phaseDocument:
		return errCallPhase
	}
	s.deliverLocked(c, callEvent{kind: evResult, result: body})
	return nil
}

func (s *Service) onNavigating(msg seam.WebMCPPageMessage) error {
	var body seam.WebMCPPageNavigating
	if err := decodeBody(msg.Body, &body); err != nil {
		return err
	}
	if !validCallID(body.CallID) {
		return errCallID
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.callForLocked(msg, body.CallID)
	if c == nil {
		return errLateResult
	}
	if c.phase != phaseExecuting {
		return errCallPhase
	}
	if c.prepared.tool.tool.Kind != seam.WebMCPToolDeclarative {
		return errNotDeclare
	}
	c.phase = phaseNavigating
	s.deliverLocked(c, callEvent{kind: evNavigating})
	return nil
}

func (s *Service) onInteraction(msg seam.WebMCPPageMessage) error {
	var body seam.WebMCPPageInteraction
	if err := decodeBody(msg.Body, &body); err != nil {
		return err
	}
	if err := validateInteraction(body); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.callForLocked(msg, body.CallID)
	if c == nil {
		return errLateResult
	}
	if c.phase != phaseExecuting {
		return errCallPhase
	}
	s.deliverLocked(c, callEvent{kind: evInteraction, interaction: body})
	return nil
}
