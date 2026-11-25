package bridge

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Each viewer streams the journal for its most recently hydrated attachment.
// Other attachments still use the ordinary invalidation and replay path.
type viewerFrameStream struct {
	ch      seam.PageChannel
	deps    Deps
	ctx     context.Context
	cancel  context.CancelFunc
	backlog *viewerBacklog
	mu      sync.Mutex
	watched seam.AttachmentCoordinate
	after   int64
	sink    seam.StateChangeSink
	// Pacing against a socket that cannot take frames as fast as they arrive.
	pageBytes  int
	retry      time.Duration
	retryTimer *time.Timer
	resync     bool
}

func newViewerFrameStream(ch seam.PageChannel, deps Deps) *viewerFrameStream {
	ctx, cancel := context.WithCancel(context.Background())
	s := &viewerFrameStream{ch: ch, deps: deps, ctx: ctx, cancel: cancel,
		pageBytes: viewerFramePageBytes, retry: viewerRetryInitial}
	if deps.Log != nil && deps.Endpoint != nil {
		s.backlog = newViewerBacklog(deps.Log, string(deps.Endpoint.EndpointID))
	}
	return s
}

func (s *viewerFrameStream) stop() {
	s.cancel()
	s.mu.Lock()
	if s.retryTimer != nil {
		s.retryTimer.Stop()
	}
	s.mu.Unlock()
	if s.backlog != nil {
		s.backlog.stop()
	}
}

func (s *viewerFrameStream) watch(reply seam.ConversationHydrationReply) {
	a := reply.Attachment
	if a.Closed || a.AttachmentID == "" || a.EndpointID != s.deps.Endpoint.EndpointID {
		return
	}
	coord := seam.AttachmentCoordinate{
		Endpoint: *s.deps.Endpoint, AttachmentID: a.AttachmentID,
		ConversationID: a.ConversationID, AttachmentRevision: a.Revision,
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx.Err() != nil {
		return
	}
	if s.watched == coord {
		s.after = max(s.after, reply.SnapshotSequence)
	} else {
		s.watched, s.after = coord, reply.SnapshotSequence
		s.resync = false
	}
	s.wakeLocked()
}

// Catch up frames committed between early hydration and full subscription.
// watch and enable share the same cursor regardless of which runs first.
func (s *viewerFrameStream) enable(sink seam.StateChangeSink) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sink = sink
	s.wakeLocked()
}

func (s *viewerFrameStream) wakeLocked() {
	if s.sink != nil && s.watched.AttachmentID != "" && s.ctx.Err() == nil {
		s.sink.Changed(seam.StateTopicConversationFrames, string(s.watched.ConversationID), s.after)
	}
}

// queueDepth reads the socket's pending output; a transport without a bounded queue reads as empty.
func (s *viewerFrameStream) queueDepth() (bytes int64, messages int) {
	if q, ok := s.ch.(queueDepthReader); ok {
		return q.QueuedBytes(), q.QueuedMessages()
	}
	return 0, 0
}

// deliver runs on the viewer's state-publisher worker. The journal append
// only enqueues a wake. It sends pages straight through has_more, each cut at
// about pageBytes, and holds a page back (cursor unmoved, retried on a timer)
// while the socket still has a backlog queued. A failed read or post leaves
// ordinary replay available.
func (s *viewerFrameStream) deliver(scope string) (handled, more bool) {
	s.mu.Lock()
	coord, after, resync := s.watched, s.after, s.resync
	s.mu.Unlock()
	if string(coord.ConversationID) != scope || coord.AttachmentID == "" {
		return false, false
	}
	if s.ctx.Err() != nil {
		return true, false
	}
	if resync {
		var ok bool
		if after, ok = s.leaveResync(coord, after); !ok {
			return false, false // the page is pulling; ordinary invalidations continue
		}
	}
	for {
		if s.ctx.Err() != nil {
			return true, false
		}
		start := time.Now()
		s.mu.Lock()
		budget := s.pageBytes
		s.mu.Unlock()
		page, err := ReadViewerFramePage(s.ctx, s.deps, coord, after, budget)
		if err != nil {
			if errors.Is(err, context.Canceled) {
				return true, false
			}
			s.mu.Lock()
			if s.watched == coord {
				s.watched = seam.AttachmentCoordinate{}
			}
			s.mu.Unlock()
			s.deps.Log.Info("viewer frames fell back to replay", "module", "bridge", "receipt", true,
				"endpoint_id", coord.Endpoint.EndpointID, "conversation_id", coord.ConversationID,
				"attachment_id", coord.AttachmentID, "after_sequence", after, "cause", err)
			return false, false
		}
		if page.ThroughSequence <= after {
			s.noteCaughtUp()
			return true, false
		}
		queued, queuedMessages := s.queueDepth()
		if queued > viewerQueueHighBytes || queuedMessages >= viewerQueueHighMessages {
			return s.holdBack(coord, after, page, queued, queuedMessages)
		}
		kind, payload := OutboundWire(KindEvent, seam.SchemaViewerFramePage, string(seam.NewOpaqueID()),
			seam.ViewerFramePage{AfterSequence: after, Page: page})
		s.mu.Lock()
		if s.watched != coord || s.after != after || s.ctx.Err() != nil {
			s.mu.Unlock()
			return true, false
		}
		err = s.ch.PostToPage(seam.ModuleBridge, kind, payload)
		if err == nil {
			s.after, s.retry = page.ThroughSequence, viewerRetryInitial
		}
		s.mu.Unlock()
		if err != nil {
			s.deps.Log.Warn("viewer frames post failed", "module", "bridge", "receipt", true,
				"endpoint_id", coord.Endpoint.EndpointID, "conversation_id", coord.ConversationID,
				"attachment_id", coord.AttachmentID, "after_sequence", after, "cause", err)
			return false, false
		}
		if s.backlog != nil {
			s.backlog.posted(coord, after, page, queued, frameLag(page))
		}
		s.deps.Log.Debug("viewer frames posted", "module", "bridge", "receipt", true,
			"endpoint_id", coord.Endpoint.EndpointID, "conversation_id", coord.ConversationID,
			"attachment_id", coord.AttachmentID, "after_sequence", after, "through_sequence", page.ThroughSequence,
			"frames", len(page.Frames), "has_more", page.HasMore, "queued_bytes", queued, "elapsed_ms", time.Since(start).Milliseconds())
		after = page.ThroughSequence
		if !page.HasMore {
			s.noteCaughtUp()
			return true, false
		}
	}
}

// noteCaughtUp ends a behind period and returns pacing to the normal page size.
func (s *viewerFrameStream) noteCaughtUp() {
	s.mu.Lock()
	s.pageBytes, s.retry = viewerFramePageBytes, viewerRetryInitial
	s.mu.Unlock()
	if s.backlog != nil {
		s.backlog.caughtUp()
	}
}
