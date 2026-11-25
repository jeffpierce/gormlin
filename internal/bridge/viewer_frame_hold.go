package bridge

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// holdBack is called with a page ready and the socket queue too full to take it. The
// cursor stays where it is, so nothing is skipped or reordered; the next attempt reads a
// bigger page after a growing delay. If the oldest unsent frame has waited past
// viewerResyncLag, the stream stops pushing instead and the page pulls the rest.
func (s *viewerFrameStream) holdBack(coord seam.AttachmentCoordinate, after int64, page seam.ConversationFramePage,
	queued int64, queuedMessages int) (handled, more bool) {
	lag := frameLag(page)
	if s.backlog != nil {
		lag = max(lag, s.backlog.heldBack(queued, page, lag))
	}
	s.mu.Lock()
	if s.watched != coord || s.ctx.Err() != nil {
		s.mu.Unlock()
		return true, false
	}
	if lag >= viewerResyncLag {
		s.resync = true
		s.mu.Unlock()
		s.deps.Log.Warn("viewer.stream.resync", "module", "bridge", "receipt", true,
			"endpoint_id", coord.Endpoint.EndpointID, "conversation_id", coord.ConversationID,
			"attachment_id", coord.AttachmentID, "after_sequence", after, "queued_bytes", queued,
			"queued_messages", queuedMessages, "ms_behind", lag.Milliseconds(),
			"decision", "stop_pushing_page_pulls_from_its_cursor")
		return false, false // the publisher sends the ordinary invalidation; the page pulls
	}
	delay := s.retry
	s.retry = min(s.retry*2, viewerRetryMax)
	s.pageBytes = min(s.pageBytes*2, viewerFramePageBytesMax)
	if s.retryTimer == nil {
		s.retryTimer = time.AfterFunc(delay, func() {
			s.mu.Lock()
			s.retryTimer = nil
			s.wakeLocked()
			s.mu.Unlock()
		})
	}
	s.mu.Unlock()
	s.deps.Log.Debug("viewer frames held back", "module", "bridge", "receipt", true,
		"endpoint_id", coord.Endpoint.EndpointID, "conversation_id", coord.ConversationID,
		"after_sequence", after, "queued_bytes", queued, "queued_messages", queuedMessages,
		"retry_ms", delay.Milliseconds(), "ms_behind", lag.Milliseconds())
	return true, false
}

// leaveResync returns the stream to pushing once the page has pulled and acknowledged
// everything the journal holds. It reports the cursor to push from, or false while the
// page is still catching up (it acknowledges after each page it pulls).
func (s *viewerFrameStream) leaveResync(coord seam.AttachmentCoordinate, after int64) (int64, bool) {
	attachment, err := s.deps.Conversations.ValidateAttachment(s.ctx, coord)
	if err != nil {
		return after, false
	}
	acked := attachment.AcknowledgedSequence
	rest, err := s.deps.Journal.ReadFrames(s.ctx, coord, acked, 1)
	if err != nil || len(rest.Frames) > 0 || rest.HasMore {
		return after, false
	}
	s.mu.Lock()
	if s.watched != coord {
		s.mu.Unlock()
		return after, false
	}
	s.after, s.resync = acked, false
	s.mu.Unlock()
	s.noteCaughtUp()
	s.deps.Log.Info("viewer.stream.resync_done", "module", "bridge", "receipt", true,
		"endpoint_id", coord.Endpoint.EndpointID, "conversation_id", coord.ConversationID,
		"attachment_id", coord.AttachmentID, "resume_after_sequence", acked, "decision", "push_resumed")
	return acked, true
}
