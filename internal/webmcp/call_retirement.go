package webmcp

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const cancelPostTimeout = 5 * time.Second

// finishCall transfers ownership, rather than abandoning a started native
// callback when the caller stops. The original slot and ID stay reserved.
func (s *Service) finishCall(c *call) {
	c.stopPosts() // can cancel queued work only, never undo a started send
	s.mu.Lock()
	removed := c.open != nil
	if c.open != nil {
		delete(s.opens, c.open.view.InteractionID)
		c.open = nil
	}
	for id, pc := range s.consents {
		if pc.call == c {
			delete(s.consents, id)
			removed = true
		}
	}
	s.mu.Unlock()
	if removed {
		s.changed()
	}
	if len(c.posts) == 0 && (c.delivery == seam.WebMCPDeliveryNotStarted || c.resultObserved) && s.sealIngressIfReady(c) {
		s.release(c)
		return
	}
	go s.retireCall(c)
}

func (s *Service) settlePosts(c *call) {
	for _, receipt := range c.posts {
		o, _ := receipt.Wait(context.Background())
		s.log.Info("webmcp.post.reconciled", "receipt", true, "call_id", c.id,
			"dispatch_id", o.DispatchID, "settled", o.Settled, "delivery", o.Delivery, "cause", o.Code)
	}
	// All earlier posts now have exact native ordering. Do not infer rollback.
	if c.executePost != nil {
		o, _ := c.executePost.Observe()
		if !c.resultObserved {
			c.delivery = o.Delivery
		}
		c.executePost = nil
	}
	c.posts = nil
}

// retireCall has no page effect authority except one best-effort same-call
// Cancel after Execute dispatch settles. A permanently stuck native callback
// keeps this bounded-capacity owner reachable; Close reports its wait timeout.
func (s *Service) retireCall(c *call) {
	defer s.release(c)
	s.settlePosts(c)
	s.joinIngress(c, false)
	if !c.resultObserved {
		s.retiredResult(c)
	}
	if !c.resultObserved && c.delivery != seam.WebMCPDeliveryNotStarted {
		s.cancelPage(c)
		s.retiredResult(c) // a result may arrive during the bounded Cancel wait
		// A late page result is still tied to this reservation until its original
		// bounded execution lifetime ends. Lifecycle loss ends page observation,
		// but never discards a pending native receipt.
		remaining := time.Until(c.deadline)
		if remaining > 0 && !c.contextGone {
			timer := time.NewTimer(remaining)
		wait:
			for !c.resultObserved {
				select {
				case ev := <-c.events:
					if ev.kind == evResult {
						c.resultObserved, c.delivery = true, seam.WebMCPDeliveryDispatched
					}
				case <-c.term:
					s.retiredResult(c)
					break wait
				case <-timer.C:
					break wait
				}
			}
			timer.Stop()
		}
	}
	s.settlePosts(c) // Cancel itself may outlive its five-second wait
	s.joinIngress(c, true)
	s.retiredResult(c)
	s.log.Info("webmcp.call.retired", "receipt", true, "operation_id", c.caller.OperationID,
		"call_id", c.id, "context_id", c.prepared.context.ContextID, "delivery", c.delivery,
		"settlement_observed", c.resultObserved, "effect_uncertain", c.delivery != seam.WebMCPDeliveryNotStarted && !c.resultObserved,
		"replayed", false)
}

// Retained cancellation owners need only settlement evidence, never a copy of
// the late page value or a read of a replacement document's title.
func (s *Service) retiredResult(c *call) {
	for {
		select {
		case ev := <-c.events:
			if ev.kind == evResult {
				c.resultObserved, c.delivery = true, seam.WebMCPDeliveryDispatched
			}
		default:
			return
		}
	}
}

func (s *Service) cancelPage(c *call) {
	s.mu.Lock()
	target := c.context
	s.mu.Unlock()
	cause := c.cancelCause
	if cause == "" {
		cause = seam.WebMCPCancelOperation
	}
	ctx, cancel := context.WithTimeout(context.Background(), cancelPostTimeout)
	defer cancel()
	delivery, _, werr := s.postBody(ctx, c, target,
		seam.WebMCPHostCancel{Type: seam.WebMCPMsgCancel, CallID: c.id, Cause: cause})
	code := ""
	if werr != nil {
		code = werr.Cause
	}
	s.log.Info("webmcp.call.cancel_attempted", "receipt", true, "call_id", c.id,
		"context_id", target.ContextID, "delivery", delivery, "cause", code,
		"effect", "best_effort_abort_does_not_prove_rollback")
}
