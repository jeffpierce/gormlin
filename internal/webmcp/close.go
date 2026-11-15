package webmcp

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func failClosing() *seam.WebMCPError {
	return fail(seam.CodeWebMCPContextGone, seam.WebMCPCauseServiceClosing, "")
}

// Close fences admission and cancels queued posts, then observes the same call
// and native receipt owners. Timeout does not clear them or imply settlement.
// It is safe to repeat Close; Resume is only for a matching reversible Stay.
func (s *Service) Close(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	s.beginClose(false)
	for {
		s.mu.Lock()
		done, changed := len(s.calls) == 0, s.callsChanged
		s.mu.Unlock()
		if done {
			return nil
		}
		select {
		case <-changed:
		case <-ctx.Done():
			s.log.Warn("webmcp.service.close_pending", "receipt", true, "effect", "call_and_post_owners_retained")
			return ctx.Err()
		}
	}
}

func (s *Service) beginClose(permanent bool) {
	s.mu.Lock()
	if !permanent && s.stopped {
		s.mu.Unlock()
		return
	}
	pending, stopped := s.closeAdmissionLocked(permanent)
	s.mu.Unlock()
	s.log.Info("webmcp.service.closing", "receipt", true, "pending_calls", pending, "permanent", stopped)
	s.changed()
}

// No logging/push/dependency wait here: permanent Stop must remain bounded even
// if an already admitted producer is still inside a dependency or state sink.
func (s *Service) closeAdmissionLocked(permanent bool) (pending int, stopped bool) {
	s.closing = true
	s.stopped = s.stopped || permanent
	pending, stopped = len(s.calls), s.stopped
	for _, c := range s.calls {
		c.stopPosts()
		s.terminateLocked(c, nil, failClosing())
	}
	// Remove pushed prompts immediately, without waiting behind a settings
	// write. A write already claimed under this same gate remains owned by its
	// call; any unclaimed answer now fails exact prompt identity admission.
	clear(s.consents)
	clear(s.opens)
	return pending, stopped
}

func (s *Service) Resume() {
	s.mu.Lock()
	allowed, retained := !s.stopped && s.lifetime.Err() == nil, len(s.calls)
	if allowed {
		s.closing = false
	}
	s.mu.Unlock()
	if allowed {
		s.log.Info("webmcp.service.resumed", "receipt", true, "retained_calls", retained, "replayed", false)
	}
}
