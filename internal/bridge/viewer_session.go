package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/hostwire"
	"github.com/jeffpierce/gormlin/internal/seam"
)

var ErrViewerRetired = errors.New("bridge: viewer retired")

// ViewerSession owns a viewer router, subscription and transport, not shared work.
// The host owns the endpoint and must stop its receive pump before cleanup.
type ViewerSession struct {
	mu               sync.Mutex
	router           *Router
	closer           io.Closer
	deps             Deps
	ready            hostwire.HostReady
	fanout           *StateFanout
	sub              *StateSubscription
	started, retired bool
	done             chan struct{}
	cause            error
}

// NewViewerSession requires a transport whose Close is idempotent and unblocks posts.
func NewViewerSession(ch seam.PageChannel, deps Deps, ready hostwire.HostReady, fanout *StateFanout) (*ViewerSession, error) {
	if ch == nil {
		return nil, errors.New("bridge: viewer page channel is required")
	}
	closer, ok := ch.(io.Closer)
	if !ok {
		return nil, errors.New("bridge: viewer transport must support Close to unblock delivery")
	}
	if err := validateNormalDeps(deps); err != nil {
		return nil, err
	}
	if fanout == nil {
		return nil, errors.New("bridge: host state fanout is required")
	}
	if deps.Log == nil {
		deps.Log = slog.Default()
	}
	s := &ViewerSession{closer: closer, deps: deps, ready: ready, fanout: fanout, done: make(chan struct{})}
	// Attach installs a host-lifetime browser extension subscription. Construct
	// the same router without that host-owned side effect for this viewer.
	s.router = &Router{ch: ch, log: deps.Log, viewerFrames: newViewerFrameStream(ch, deps)}
	s.router.setLanes(deps.Lanes)
	ch.OnPageMessage(s.handle)
	return s, nil
}

// Start queues ready before subscribing and accepting ingress. The host must
// not start the receive pump until Start succeeds.
func (s *ViewerSession) Start() error {
	s.mu.Lock()
	if s.retired {
		s.mu.Unlock()
		return ErrViewerRetired
	}
	if s.started {
		s.mu.Unlock()
		return nil
	}
	kind, payload := OutboundWire(KindEvent, hostwire.SchemaHostReady, string(seam.NewOpaqueID()), s.ready)
	err := s.router.ch.PostToPage(seam.ModuleBridge, kind, payload)
	if err == nil {
		s.sub, err = s.fanout.Subscribe(s.router, StateSubscriptionOptions{})
	}
	if err == nil {
		s.started = true
		sub := s.sub
		s.mu.Unlock()
		go s.watch(sub)
		s.deps.Log.Info("viewer.started", "module", "bridge", "receipt", true)
		return nil
	}
	s.fenceLocked(err)
	s.mu.Unlock()
	s.deps.Log.Error("viewer.start_failed", "module", "bridge", "cause", err)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return errors.Join(fmt.Errorf("bridge: viewer start: %w", err), s.Retire(ctx))
}

func (s *ViewerSession) handle(kind string, raw json.RawMessage) {
	s.mu.Lock()
	admitted := s.started && !s.retired
	s.mu.Unlock()
	if !admitted {
		s.deps.Log.Warn("viewer.ingress_refused", "module", "bridge", "cause", "viewer_not_started_or_retired")
		return
	}
	// A request admitted here belongs to shared lanes and may outlive the viewer.
	s.router.handle(kind, raw, s.deps)
}

// Done is the ingress fence, not completion of transport cleanup.
func (s *ViewerSession) Done() <-chan struct{} { return s.done }
func (s *ViewerSession) Err() error            { s.mu.Lock(); defer s.mu.Unlock(); return s.cause }
func (s *ViewerSession) fenceLocked(cause error) {
	if !s.retired {
		s.retired, s.cause = true, cause
		s.router.viewerFrames.stop()
		close(s.done)
	}
}

func (s *ViewerSession) watch(sub *StateSubscription) {
	<-sub.Done()
	cause := sub.Err()
	s.mu.Lock()
	alreadyRetired := s.retired
	s.fenceLocked(cause)
	s.mu.Unlock()
	if alreadyRetired {
		return
	}
	s.deps.Log.Info("viewer.subscription_stopped", "module", "bridge", "cause", cause)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.Retire(ctx); err != nil {
		s.deps.Log.Error("viewer.cleanup_retry_required", "module", "bridge", "cause", err)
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
	s.mu.Unlock()
	if sub != nil {
		sub.Stop()
	}
	if err := s.closer.Close(); err != nil {
		s.deps.Log.Error("viewer.transport_close_failed", "module", "bridge", "cause", err)
		return s.retireError(fmt.Errorf("bridge: viewer transport close: %w", err))
	}
	if sub != nil {
		select {
		case <-sub.joined:
		case <-ctx.Done():
			return s.retireError(fmt.Errorf("bridge: viewer delivery join: %w", ctx.Err()))
		}
	}
	s.deps.Log.Info("viewer.retired", "module", "bridge", "receipt", true)
	return nil
}

// Preserve cleanup failures for the host even if a later retry succeeds.
func (s *ViewerSession) retireError(err error) error {
	s.mu.Lock()
	s.cause = errors.Join(s.cause, err)
	s.mu.Unlock()
	return err
}
