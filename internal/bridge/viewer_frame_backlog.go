package bridge

import (
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	// Frame pages go out about this big. After a post is held back the budget doubles up to
	// viewerFramePageBytesMax so the backlog leaves in fewer, larger messages.
	viewerFramePageBytes    = 64 << 10
	viewerFramePageBytesMax = 1 << 20
	// A post waits while this much is already queued for the socket: the queue closes the
	// whole session when it overflows (64 messages / 128 MB), a frame backlog must never do that.
	viewerQueueHighBytes    = 256 << 10
	viewerQueueHighMessages = 32
	viewerRetryInitial      = 100 * time.Millisecond
	viewerRetryMax          = 2 * time.Second
	// Past this lag the stream stops pushing and the page pulls the rest itself.
	viewerResyncLag       = 10 * time.Second
	viewerSummaryQuiet    = time.Second
	viewerBehindWarnEvery = 5 * time.Second
)

// queueDepthReader is implemented by transports with a bounded output queue (the phone's
// socket). A transport without one is never held back.
type queueDepthReader interface {
	QueuedBytes() int64
	QueuedMessages() int
}

// viewerBacklog records one viewer's stream: a summary per burst of pages, and the
// behind / caught-up transitions while the socket cannot take frames as fast as they arrive.
type viewerBacklog struct {
	log        *slog.Logger
	endpointID string
	convID     string

	mu          sync.Mutex
	burst       viewerBurst
	quiet       *time.Timer
	behindSince time.Time
	lastWarn    time.Time
}

type viewerBurst struct {
	active           bool
	from, through    int64
	frames, pages    int
	bytes, maxQueued int64
	maxLag           time.Duration
}

func newViewerBacklog(log *slog.Logger, endpointID string) *viewerBacklog {
	return &viewerBacklog{log: log, endpointID: endpointID}
}

// posted records one page that was accepted by the transport.
func (b *viewerBacklog) posted(coord seam.AttachmentCoordinate, after int64, page seam.ConversationFramePage, queued int64, lag time.Duration) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.convID = string(coord.ConversationID)
	if !b.burst.active {
		b.burst = viewerBurst{active: true, from: after}
	}
	b.burst.through = page.ThroughSequence
	b.burst.frames += len(page.Frames)
	b.burst.pages++
	for _, f := range page.Frames {
		b.burst.bytes += int64(len(f.Payload))
	}
	b.burst.maxQueued = max(b.burst.maxQueued, queued)
	b.burst.maxLag = max(b.burst.maxLag, lag)
	if b.quiet == nil {
		b.quiet = time.AfterFunc(viewerSummaryQuiet, b.flushQuiet)
	} else {
		b.quiet.Reset(viewerSummaryQuiet)
	}
}

func (b *viewerBacklog) flushQuiet() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.flushLocked()
}

// stop writes the open burst's summary now; the viewer is going away.
func (b *viewerBacklog) stop() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.quiet != nil {
		b.quiet.Stop()
	}
	b.flushLocked()
}

func (b *viewerBacklog) flushLocked() {
	u := b.burst
	if !u.active {
		return
	}
	b.burst = viewerBurst{}
	b.log.Info("viewer.stream.summary", "module", "bridge", "endpoint_id", b.endpointID, "conversation_id", b.convID,
		"from_seq", u.from, "through_seq", u.through, "frames", u.frames, "bytes", u.bytes, "pages", u.pages,
		"max_queued_bytes", u.maxQueued, "max_lag_ms", u.maxLag.Milliseconds())
}

// heldBack records that a page was ready but the socket queue was too full to take it. It
// returns how long the oldest unsent frame has waited, and logs at most every 5 s.
func (b *viewerBacklog) heldBack(queuedBytes int64, page seam.ConversationFramePage, lag time.Duration) time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := time.Now()
	if b.behindSince.IsZero() {
		b.behindSince = now.Add(-lag)
	}
	if now.Sub(b.lastWarn) >= viewerBehindWarnEvery {
		b.lastWarn = now
		b.log.Warn("viewer.stream.behind", "module", "bridge", "endpoint_id", b.endpointID, "conversation_id", b.convID,
			"queued_bytes", queuedBytes, "behind_frames", len(page.Frames), "behind_more", page.HasMore,
			"ms_behind", now.Sub(b.behindSince).Milliseconds())
	}
	return now.Sub(b.behindSince)
}

// caughtUp ends a behind period, if one was open.
func (b *viewerBacklog) caughtUp() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.behindSince.IsZero() {
		return
	}
	behind := time.Since(b.behindSince)
	b.behindSince, b.lastWarn = time.Time{}, time.Time{}
	b.log.Info("viewer.stream.caught_up", "module", "bridge", "endpoint_id", b.endpointID,
		"conversation_id", b.convID, "behind_ms", behind.Milliseconds())
}

// frameLag is how long the oldest frame of the page has been waiting to be sent.
func frameLag(page seam.ConversationFramePage) time.Duration {
	if len(page.Frames) == 0 || page.Frames[0].CreatedAt.IsZero() {
		return 0
	}
	return max(0, time.Since(page.Frames[0].CreatedAt))
}
