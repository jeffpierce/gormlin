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

	"github.com/jeffpierce/gormlin/internal/computeruse"
	"github.com/jeffpierce/gormlin/internal/hostwire"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// StartupDeps contains the real read/control owners available while normal
// composition runs. There is one PageChannel handler for the whole lifetime.
type StartupDeps struct {
	ProviderAdmin          seam.ProviderAdminReader
	ComputerUse            *computeruse.Service
	HostDiagnostics        seam.HostDiagnostics
	WindowControl          WindowControlHandler
	ShellFocusObservation  ShellFocusObservationHandler
	ShellFocusDebugEnabled func() bool
	Endpoint               *seam.SurfaceEndpoint
	Lanes                  *Lanes
	Log                    *slog.Logger
}

type startupRequest struct {
	kind string
	raw  json.RawMessage
	at   time.Time
	env  Envelope
}

type StartupSession struct {
	ch                seam.PageChannel
	deps              StartupDeps
	log               *slog.Logger
	router            *Router
	stateSubscription *StateSubscription
	mu                sync.RWMutex
	closed            bool
	closing           bool
	normal            Deps
	normalSet         bool
	draining          bool
	queued            []startupRequest
	closeSafeBrowser  BrowserControlHandler
	workers           sync.WaitGroup
}

func AttachStartup(ch seam.PageChannel, deps StartupDeps) *StartupSession {
	log := deps.Log
	if log == nil {
		log = slog.Default()
	}
	s := &StartupSession{ch: ch, deps: deps, log: log}
	s.router = &Router{ch: ch, log: log}
	ch.OnPageMessage(s.handle)
	return s
}

func (s *StartupSession) OutboundRouter() *Router { return s.router }

// InstallCloseSafeBrowser exposes only retained state, prompt answers and
// retry/stop controls. It does not publish normal readiness or queued work.
func (s *StartupSession) InstallCloseSafeBrowser(handler BrowserControlHandler) {
	s.mu.Lock()
	s.closeSafeBrowser = handler
	s.mu.Unlock()
}

func (s *StartupSession) Publish(normal Deps) (*Router, error) {
	if err := validateNormalDeps(normal); err != nil {
		return nil, err
	}
	s.mu.Lock()
	if s.closed || s.closing {
		s.mu.Unlock()
		return nil, fmt.Errorf("bridge: startup session is closed")
	}
	if s.normalSet {
		s.mu.Unlock()
		return s.router, nil
	}
	if normal.StateFanout != nil {
		sub, err := normal.StateFanout.Subscribe(s.router, StateSubscriptionOptions{})
		if err != nil {
			s.mu.Unlock()
			return nil, fmt.Errorf("bridge: native state subscription: %w", err)
		}
		s.stateSubscription = sub
	}
	s.normal, s.normalSet, s.draining = normal, true, true
	s.workers.Add(1)
	count := len(s.queued)
	s.mu.Unlock()
	s.router.setLanes(normal.Lanes)
	s.router.subscribeBrowserExtensions(normal)
	if normal.StateFanout == nil {
		sink := publishedStateSink(s.router.StateChanges(), normal.StateObserver)
		for _, source := range normal.StateSources {
			source.SetStateChangeSink(sink)
		}
	}
	s.log.Info("startup requests released", "module", string(seam.ModuleBridge), "receipt", true, "queue_depth", count)
	go func() { defer s.workers.Done(); s.drain() }()
	return s.router, nil
}

func (s *StartupSession) drain() {
	for {
		s.mu.Lock()
		if s.closed || s.closing || len(s.queued) == 0 {
			s.draining = false
			s.mu.Unlock()
			return
		}
		q := s.queued[0]
		s.queued[0] = startupRequest{}
		s.queued = s.queued[1:]
		normal := s.normal
		depth := len(s.queued)
		s.mu.Unlock()
		s.log.Info("startup request dispatched", "module", string(seam.ModuleBridge), "correlation_id", q.env.CorrelationID,
			"schema_version", q.env.SchemaVersion, "queue_wait_ms", time.Since(q.at).Milliseconds(), "queue_depth", depth)
		s.router.handleEnvelope(q.env, normal)
	}
}

func (s *StartupSession) Close() {
	s.mu.Lock()
	if s.closed {
		sub := s.stateSubscription
		s.mu.Unlock()
		s.workers.Wait()
		s.router.closeStateChanges()
		if sub != nil {
			sub.Close()
		}
		return
	}
	s.closed = true
	if s.stateSubscription != nil {
		s.stateSubscription.Stop()
	}
	s.router.stopStateChanges()
	queued := s.queued
	s.queued = nil
	s.mu.Unlock()
	for _, q := range queued {
		s.replyFixed(q.env, seam.CodeCancelled, "The application closed before this request started.")
	}
	s.workers.Wait()
	// Retain the page transport until every admitted invalidation post and
	// its receipt has returned. Reversible close/Stay never stops this sink.
	s.router.closeStateChanges()
	if s.stateSubscription != nil {
		s.stateSubscription.Close()
	}
}

func (s *StartupSession) Depth() int { s.mu.RLock(); defer s.mu.RUnlock(); return len(s.queued) }

func (s *StartupSession) PostState(status seam.StartupStatus) error {
	corr := string(seam.NewOpaqueID())
	kind, payload := OutboundWire(KindEvent, seam.SchemaStartupStatus, corr, status)
	return s.router.postState(kind, payload, corr)
}
func (s *StartupSession) PostReady(ready hostwire.HostReady) error { return s.router.PostReady(ready) }

func (s *StartupSession) handle(kind string, raw json.RawMessage) {
	var epoch context.Context
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	if s.deps.Lanes != nil {
		epoch = s.deps.Lanes.requestEpoch()
	}
	s.workers.Add(1)
	s.mu.Unlock()
	defer s.workers.Done()
	env, err := Decode(kind, raw)
	if err != nil {
		s.router.handle(kind, raw, Deps{})
		return
	}
	if !KnownSchema(env.Kind, env.SchemaVersion) {
		s.router.handle(kind, raw, Deps{})
		return
	}
	if s.deps.Lanes != nil {
		env = s.deps.Lanes.captureRequestFrom(env, epoch)
	}
	s.mu.Lock()
	if s.closed || (s.closing && !closeSafeRequest(env)) || (env.admission != nil && env.admission.ctx.Err() != nil) {
		s.mu.Unlock()
		s.replyFixed(env, seam.CodeCancelled, "The application is closing.")
		return
	}
	normal, ready := s.normal, s.normalSet && !s.draining
	if ready {
		s.mu.Unlock()
		s.router.handleEnvelope(env, normal)
		return
	}
	if env.SchemaVersion == SchemaBrowserControl && env.Kind == KindCommand && s.closeSafeBrowser != nil {
		var command BrowserControlEvent
		if json.Unmarshal(env.Payload, &command) == nil && CloseSafeBrowserAction(command.Action) {
			handler := s.closeSafeBrowser
			s.mu.Unlock()
			s.router.handleEnvelope(env, Deps{BrowserControl: handler, Endpoint: s.deps.Endpoint, Lanes: s.deps.Lanes, Log: s.log})
			return
		}
	}
	immediate := env.SchemaVersion == SchemaHostDiagnostics && env.Kind == KindQuery ||
		env.SchemaVersion == SchemaProviderTopologyRead && env.Kind == KindQuery ||
		env.SchemaVersion == seam.SchemaUIEvent && env.Kind == KindCommand ||
		env.SchemaVersion == SchemaWindowControl && env.Kind == KindCommand ||
		env.SchemaVersion == computeruse.Schema && (env.Kind == KindQuery || env.Kind == KindCommand)
	if immediate {
		s.mu.Unlock()
		s.router.handleEnvelope(env, Deps{ProviderAdmin: s.deps.ProviderAdmin, HostDiagnostics: s.deps.HostDiagnostics,
			ComputerUse:   s.deps.ComputerUse,
			WindowControl: s.deps.WindowControl, ShellFocusObservation: s.deps.ShellFocusObservation,
			ShellFocusDebugEnabled: s.deps.ShellFocusDebugEnabled,
			Endpoint:               s.deps.Endpoint, Lanes: s.deps.Lanes, Log: s.log})
		return
	}
	if s.closing {
		s.mu.Unlock()
		s.replyFixed(env, seam.CodeCancelled, "The application is closing before this route is ready.")
		return
	}
	s.queued = append(s.queued, startupRequest{kind: kind, raw: append(json.RawMessage(nil), raw...), at: time.Now(), env: env})
	depth := len(s.queued)
	s.mu.Unlock()
	s.log.Info("startup request queued", "module", string(seam.ModuleBridge), "receipt", true, "correlation_id", env.CorrelationID,
		"schema_version", env.SchemaVersion, "queue_depth", depth)
}

func (s *StartupSession) replyFixed(env Envelope, code seam.Code, msg string) {
	kind, payload := ErrorReply(env.CorrelationID, code, msg, env)
	if err := s.ch.PostToPage(seam.ModuleBrowser, kind, payload); err != nil {
		if errors.Is(err, io.ErrClosedPipe) {
			s.log.Info("bridge.page_closed", "module", string(seam.ModuleBridge),
				"op_id", env.CorrelationID, "decision", "page_closed", "cause", "io.ErrClosedPipe",
				"correlation_id", env.CorrelationID)
			return
		}
		s.log.Error("startup bridge post failed", "module", string(seam.ModuleBridge), "correlation_id", env.CorrelationID, "cause", "page_channel_unavailable")
	}
}
