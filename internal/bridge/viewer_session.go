package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/hostwire"
	"github.com/jeffpierce/gormlin/internal/seam"
)

var ErrViewerRetired = errors.New("bridge: viewer retired")

const viewerStartupWaitBound = 30 * time.Second

type viewerPhase string

const (
	viewerPending viewerPhase = "pending"
	viewerEarly   viewerPhase = "early"
	viewerFull    viewerPhase = "full"
	viewerClosed  viewerPhase = "closed"
)

type viewerIngress struct {
	phase viewerPhase
	deps  Deps
}

// ViewerSession owns a viewer router, subscription and transport. The host owns
// the endpoint and shared work, and stops its receive pump before endpoint cleanup.
type ViewerSession struct {
	mu        sync.Mutex
	ingress   atomic.Pointer[viewerIngress]
	router    *Router
	closer    io.Closer
	deps      Deps // immutable initial owners
	ready     hostwire.HostReady
	fanout    *StateFanout
	sub       *StateSubscription
	deliver   chan struct{}
	log       *slog.Logger
	opened    time.Time
	waiting   []viewerRequest
	waitSeq   uint64
	waitBound time.Duration
	done      chan struct{}
	cause     error
}

type viewerRequest struct {
	id    uint64
	kind  string
	raw   json.RawMessage
	env   Envelope
	at    time.Time
	timer *time.Timer
}

// NewViewerSession constructs a standalone full viewer. The transport must
// enqueue Ready in wire order and support idempotent Close that unblocks delivery.
func NewViewerSession(ch seam.PageChannel, deps Deps, ready hostwire.HostReady, fanout *StateFanout) (*ViewerSession, error) {
	if err := validateNormalDeps(deps); err != nil {
		return nil, err
	}
	if fanout == nil {
		return nil, errors.New("bridge: host state fanout is required")
	}
	return newViewerSession(ch, deps, ready, fanout)
}

func newViewerSession(ch seam.PageChannel, deps Deps, ready hostwire.HostReady, fanout *StateFanout) (*ViewerSession, error) {
	if ch == nil {
		return nil, errors.New("bridge: viewer page channel is required")
	}
	closer, ok := ch.(io.Closer)
	if !ok {
		return nil, errors.New("bridge: viewer transport must support Close to unblock delivery")
	}
	deps = cloneDeps(deps)
	endpoint := *deps.Endpoint
	deps.Endpoint = &endpoint
	deps.ChatFirstPaint = nil
	if ready.Endpoint != nil {
		readyEndpoint := *ready.Endpoint
		ready.Endpoint = &readyEndpoint
	}
	if deps.Log == nil {
		deps.Log = slog.Default()
	}
	log := deps.Log.With("endpoint_id", endpoint.EndpointID, "host_incarnation", ready.HostIncarnation)
	deps.Log = log
	s := &ViewerSession{closer: closer, deps: deps, ready: ready, fanout: fanout,
		log: log, opened: time.Now(), waitBound: viewerStartupWaitBound, done: make(chan struct{}), deliver: make(chan struct{})}
	// Attach would install a host-lifetime browser subscription. The viewer
	// borrows those route owners while the desktop retains the subscription.
	s.router = &Router{ch: ch, log: log, viewerFrames: newViewerFrameStream(ch, deps)}
	s.router.setLanes(deps.Lanes)
	s.ingress.Store(&viewerIngress{phase: viewerPending})
	ch.OnPageMessage(s.handle)
	return s, nil
}

// Start posts the initial Ready and opens ingress. Start the receive pump after
// this succeeds. Startup viewers can then Publish on that same live transport.
func (s *ViewerSession) Start() error {
	s.mu.Lock()
	var err error
	switch s.ingress.Load().phase {
	case viewerClosed:
		s.mu.Unlock()
		return ErrViewerRetired
	case viewerEarly, viewerFull:
		s.mu.Unlock()
		return nil
	}
	if s.fanout == nil {
		err = s.postReadyLocked(s.ready)
		if err == nil {
			s.ingress.Store(&viewerIngress{phase: viewerEarly, deps: s.deps})
		}
	} else {
		err = s.publishLocked(s.deps, s.ready, s.fanout)
	}
	phase := s.ingress.Load().phase
	if err != nil {
		s.fenceLocked(err)
	}
	s.mu.Unlock()
	if err != nil {
		return s.failPublication("start", err)
	}
	s.phaseReceipt("viewer.started", phase)
	return nil
}

func (s *ViewerSession) postReadyLocked(ready hostwire.HostReady) error {
	kind, payload := OutboundWire(KindEvent, hostwire.SchemaHostReady, string(seam.NewOpaqueID()), ready)
	if err := s.router.ch.PostToPage(seam.ModuleBridge, kind, payload); err != nil {
		return fmt.Errorf("bridge: viewer ready post: %w", err)
	}
	return nil
}

func (s *ViewerSession) phaseReceipt(msg string, phase viewerPhase, attrs ...any) {
	fields := []any{"module", "bridge", "receipt", true, "phase", phase, "elapsed_ms", time.Since(s.opened).Milliseconds()}
	s.log.Info(msg, append(fields, attrs...)...)
}

func (s *ViewerSession) failPublication(action string, err error) error {
	s.phaseReceipt("viewer.ready_failed", viewerClosed, "action", action, "cause", err)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return errors.Join(err, s.Retire(ctx))
}

func (s *ViewerSession) handle(kind string, raw json.RawMessage) {
	route := s.ingress.Load()
	switch route.phase {
	case viewerEarly:
		s.handleEarly(kind, raw, route.deps)
	case viewerFull:
		// A request admitted here belongs to shared lanes and may outlive the viewer.
		s.router.handle(kind, raw, route.deps)
	default:
		s.phaseReceipt("viewer.ingress_refused", route.phase, "cause", "viewer_not_started_or_retired")
	}
}

// Done is the ingress fence, not completion of transport cleanup.
func (s *ViewerSession) Done() <-chan struct{} { return s.done }
func (s *ViewerSession) Err() error            { s.mu.Lock(); defer s.mu.Unlock(); return s.cause }

func (s *ViewerSession) fenceLocked(cause error) {
	if s.ingress.Load().phase != viewerClosed {
		s.ingress.Store(&viewerIngress{phase: viewerClosed})
		s.cause = cause
		s.router.viewerFrames.stop()
		close(s.done)
	}
}

func (s *ViewerSession) watch(sub *StateSubscription) {
	<-sub.Done()
	cause := sub.Err()
	if cause == nil {
		cause = ErrStateSubscriberClosed
	}
	s.mu.Lock()
	alreadyRetired := s.ingress.Load().phase == viewerClosed
	s.fenceLocked(cause)
	s.mu.Unlock()
	if alreadyRetired {
		return
	}
	s.phaseReceipt("viewer.subscription_stopped", viewerClosed, "cause", cause)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.Retire(ctx); err != nil {
		s.log.Error("viewer.cleanup_retry_required", "module", "bridge", "cause", err)
	}
}

// Retire fences ingress and joins only this viewer's delivery. The host retains
// the binding for retry if cleanup fails, then closes its own endpoint.
func (s *ViewerSession) Retire(ctx context.Context) error {
	if ctx == nil {
		return errors.New("bridge: viewer retirement context is nil")
	}
	s.mu.Lock()
	s.fenceLocked(ErrViewerRetired)
	sub := s.sub
	waiting := append([]viewerRequest(nil), s.waiting...)
	s.waiting = nil
	for i := range waiting {
		if waiting[i].timer != nil {
			waiting[i].timer.Stop()
		}
	}
	s.mu.Unlock()
	for _, request := range waiting {
		s.log.Info("viewer startup request dropped", "module", "bridge", "receipt", true,
			"correlation_id", request.env.CorrelationID, "schema_version", request.env.SchemaVersion,
			"cause", "viewer_retired", "queue_wait_ms", time.Since(request.at).Milliseconds())
	}
	if sub != nil {
		sub.Stop()
	}
	if err := s.closer.Close(); err != nil {
		s.log.Error("viewer.transport_close_failed", "module", "bridge", "cause", err)
		return s.retireError(fmt.Errorf("bridge: viewer transport close: %w", err))
	}
	if sub != nil {
		select {
		case <-sub.joined:
		case <-ctx.Done():
			return s.retireError(fmt.Errorf("bridge: viewer delivery join: %w", ctx.Err()))
		}
	}
	s.phaseReceipt("viewer.retired", viewerClosed)
	return nil
}

// Preserve cleanup failures for the host even if a later retry succeeds.
func (s *ViewerSession) retireError(err error) error {
	s.mu.Lock()
	s.cause = errors.Join(s.cause, err)
	s.mu.Unlock()
	return err
}
