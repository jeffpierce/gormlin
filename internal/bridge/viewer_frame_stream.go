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
	mu      sync.Mutex
	watched seam.AttachmentCoordinate
	after   int64
	sink    seam.StateChangeSink
}

func newViewerFrameStream(ch seam.PageChannel, deps Deps) *viewerFrameStream {
	ctx, cancel := context.WithCancel(context.Background())
	return &viewerFrameStream{ch: ch, deps: deps, ctx: ctx, cancel: cancel}
}

func (s *viewerFrameStream) stop() {
	s.cancel()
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
	if s.sink != nil && s.watched.AttachmentID != "" {
		s.sink.Changed(seam.StateTopicConversationFrames, string(s.watched.ConversationID), s.after)
	}
}

// deliver runs on the viewer's state-publisher worker. The journal append
// only enqueues a wake. A failed read or post leaves ordinary replay available.
func (s *viewerFrameStream) deliver(scope string) (handled, more bool) {
	s.mu.Lock()
	coord, after := s.watched, s.after
	s.mu.Unlock()
	if string(coord.ConversationID) != scope || coord.AttachmentID == "" {
		return false, false
	}
	if s.ctx.Err() != nil {
		return true, false
	}
	start := time.Now()
	page, err := ReadViewerFramePage(s.ctx, s.deps, coord, after)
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
		return true, false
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
		s.after = page.ThroughSequence
	}
	s.mu.Unlock()
	if err != nil {
		s.deps.Log.Warn("viewer frames post failed", "module", "bridge", "receipt", true,
			"endpoint_id", coord.Endpoint.EndpointID, "conversation_id", coord.ConversationID,
			"attachment_id", coord.AttachmentID, "after_sequence", after, "cause", err)
		return false, false
	}
	s.deps.Log.Debug("viewer frames posted", "module", "bridge", "receipt", true,
		"endpoint_id", coord.Endpoint.EndpointID, "conversation_id", coord.ConversationID,
		"attachment_id", coord.AttachmentID, "after_sequence", after, "through_sequence", page.ThroughSequence,
		"frames", len(page.Frames), "has_more", page.HasMore, "elapsed_ms", time.Since(start).Milliseconds())
	return true, page.HasMore
}
