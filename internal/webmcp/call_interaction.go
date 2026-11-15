package webmcp

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// openInteraction is a page waiting for the operator in the Browser
// (options.requestUserInteraction).
type openInteraction struct {
	view      seam.WebMCPOpenInteraction
	pageID    string
	call      *call
	declining bool // an operator decline is on its way to the call
}

// onInteraction handles a page's interaction message while its call executes.
func (s *Service) handleInteraction(ctx context.Context, c *call, w *waitState, msg seam.WebMCPPageInteraction) *seam.WebMCPError {
	if msg.Phase == seam.WebMCPInteractionEnd {
		if w.open == nil || w.open.pageID != msg.InteractionID {
			s.log.Debug("webmcp.interaction.ended", "call_id", c.id, "cause", "no_matching_open_interaction")
			return nil
		}
		s.closeOpenInteraction(c, w)
		w.resumeExec()
		s.log.Info("webmcp.interaction.ended", "receipt", true, "call_id", c.id, "ok", msg.OK != nil && *msg.OK)
		return nil
	}
	s.log.Debug("webmcp.interaction.requested", "call_id", c.id)
	switch {
	case w.open != nil:
		return s.refuseInteraction(ctx, c, msg.InteractionID, seam.WebMCPInteractionTabBusy)
	case w.asked >= maxInteractionsC:
		return s.refuseInteraction(ctx, c, msg.InteractionID, seam.WebMCPInteractionCallFull)
	}
	now := time.Now().UTC()
	oi := &openInteraction{pageID: msg.InteractionID, call: c, view: seam.WebMCPOpenInteraction{
		InteractionID: seam.NewOpaqueID(), OperationID: c.caller.OperationID, ConversationID: c.caller.ConversationID,
		ToolCallID: c.caller.ToolCallID, TabID: c.prepared.tabID, Origin: c.prepared.origin,
		Tool: cleanName(c.prepared.tool.tool.Name, maxAuditTool), OpenedAt: now, ExpiresAt: now.Add(interactionWait)}}
	s.mu.Lock()
	if s.closing || c.postCtx.Err() != nil {
		s.mu.Unlock()
		return failClosing()
	}
	c.open = oi
	s.opens[oi.view.InteractionID] = oi
	s.mu.Unlock()
	s.changed()
	w.open, w.openedAt = oi, now
	w.asked++
	w.stats.Count++
	w.pauseExec()
	w.inter = time.NewTimer(interactionWait)
	if werr := s.postInteraction(ctx, c, msg.InteractionID, seam.WebMCPInteractionOpen, ""); werr != nil {
		return werr
	}
	s.log.Info("webmcp.interaction.opened", "receipt", true, "operation_id", c.caller.OperationID, "call_id", c.id,
		"interaction_id", oi.view.InteractionID, "expires_in_s", int(interactionWait.Seconds()))
	return nil
}

func (s *Service) refuseInteraction(ctx context.Context, c *call, pageID, cause string) *seam.WebMCPError {
	s.log.Info("webmcp.interaction.refused", "call_id", c.id, "cause", cause)
	return s.postInteraction(ctx, c, pageID, seam.WebMCPInteractionRefused, cause)
}

// declineInteraction closes the open interaction with declined: the operator
// pressed Decline, or its 300 s passed.
func (s *Service) declineInteraction(ctx context.Context, c *call, w *waitState, cause string) *seam.WebMCPError {
	oi := w.open
	if oi == nil {
		return nil
	}
	w.stats.Declined++
	s.closeOpenInteraction(c, w)
	w.resumeExec()
	s.log.Info("webmcp.interaction.declined", "receipt", true, "operation_id", c.caller.OperationID, "call_id", c.id,
		"interaction_id", oi.view.InteractionID, "cause", cause)
	return s.postInteraction(ctx, c, oi.pageID, seam.WebMCPInteractionDeclined, cause)
}

// closeOpenInteraction removes the open interaction and adds its open time.
func (s *Service) closeOpenInteraction(c *call, w *waitState) {
	if w.open == nil {
		return
	}
	w.stats.TotalMS += time.Since(w.openedAt).Milliseconds()
	s.mu.Lock()
	delete(s.opens, w.open.view.InteractionID)
	c.open = nil
	s.mu.Unlock()
	s.changed()
	w.open = nil
	if w.inter != nil {
		w.inter.Stop()
		w.inter = nil
	}
}

func (s *Service) postInteraction(ctx context.Context, c *call, pageID, decision, cause string) *seam.WebMCPError {
	s.mu.Lock()
	target := c.context
	s.mu.Unlock()
	return s.post(ctx, c, target, seam.WebMCPHostInteraction{
		Type: seam.WebMCPMsgInteraction, CallID: c.id, InteractionID: pageID, Decision: decision, Cause: cause})
}

// AnswerInteraction declines one open interaction. The page's promise rejects
// with NotAllowedError once the call's goroutine posts the decision.
func (s *Service) AnswerInteraction(_ context.Context, a seam.WebMCPInteractionAnswer) (seam.WebMCPInteractionReply, error) {
	if werr := checkIDs(map[string]seam.OpaqueID{"interaction_id": a.InteractionID, "command_id": a.CommandID}); werr != nil {
		return seam.WebMCPInteractionReply{}, werr
	}
	if a.Decision != seam.WebMCPInteractionDecline {
		return seam.WebMCPInteractionReply{}, s.refuseAnswer(a.CommandID, seam.WebMCPCauseDecisionInvalid)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if prior, hit, conflict := s.lookupLocked(a.CommandID, answerInteraction, string(a.InteractionID)); hit {
		return prior.(seam.WebMCPInteractionReply), nil
	} else if conflict {
		return seam.WebMCPInteractionReply{}, s.refuseAnswer(a.CommandID, seam.WebMCPCauseCommandConflict)
	}
	oi := s.opens[a.InteractionID]
	if oi == nil || oi.declining {
		return seam.WebMCPInteractionReply{}, s.refuseAnswer(a.CommandID, seam.WebMCPCauseInteractionClosed)
	}
	oi.declining = true
	s.deliverLocked(oi.call, callEvent{kind: evOperatorDecline, openID: a.InteractionID})
	reply := seam.WebMCPInteractionReply{InteractionID: a.InteractionID, CommandID: a.CommandID, Decision: a.Decision}
	s.recordLocked(a.CommandID, answerInteraction, string(a.InteractionID), reply)
	s.log.Info("webmcp.interaction.decline_requested", "receipt", true, "interaction_id", a.InteractionID, "command_id", a.CommandID)
	return reply, nil
}
