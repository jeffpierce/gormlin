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
	// Chat supplies the desktop's saved conversation and journal owners and
	// first-paint callback while the rest of the host is still composing.
	Chat                   *Deps
	StartupDAG             func() seam.DAGControl
	StartupRecoveryStop    func() seam.RecoveryStopAuthority
	CommandJobs            seam.CommandJobs // already-owned jobs, exposed only through Cancel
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
	kind    string
	raw     json.RawMessage
	at      time.Time
	env     Envelope
	owner   StartupOwner
	control bool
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
	normal            Deps // a copy Publish made; the composition never touches it again
	normalSet         bool
	publishing        bool
	held              map[StartupOwner]bool
	waiting           map[StartupOwner][]startupRequest
	closeSafeBrowser  BrowserControlHandler
	workers           sync.WaitGroup
}

func AttachStartup(ch seam.PageChannel, deps StartupDeps) *StartupSession {
	log := deps.Log
	if log == nil {
		log = slog.Default()
	}
	s := &StartupSession{ch: ch, deps: snapshotStartupChat(deps), log: log}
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
	if s.normalSet || s.publishing {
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
	// The session keeps its own copy: the composition goes on mutating its master
	// Deps after this call, and the router reads this one from many goroutines.
	normal = cloneDeps(normal)
	s.normal, s.publishing = normal, true
	s.mu.Unlock()
	// Startup owners can still post through the router during setup. The full
	// dependencies take over only once this setup finishes.
	s.router.setLanes(normal.Lanes)
	s.router.subscribeBrowserExtensions(normal)
	if normal.StateFanout == nil {
		sink := publishedStateSink(s.router.StateChanges(), normal.StateObserver)
		for _, source := range normal.StateSources {
			source.SetStateChangeSink(sink)
		}
	}
	s.mu.Lock()
	s.normalSet = true
	reqs := s.takeReadyLocked()
	held := len(s.held)
	s.mu.Unlock()
	s.log.Info("startup requests released", "module", string(seam.ModuleBridge), "receipt", true, "queue_depth", len(reqs),
		"owner", string(OwnerNormal), "owners_still_held", held)
	s.dispatch(reqs, normal)
	return s.router, nil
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
	queued := s.takeAllWaitingLocked()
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

// Depth is the number of requests waiting on any owner.
func (s *StartupSession) Depth() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.depthLocked()
}

func (s *StartupSession) PostState(status seam.StartupStatus) error {
	corr := string(seam.NewOpaqueID())
	kind, payload := OutboundWire(KindEvent, seam.SchemaStartupStatus, corr, status)
	return s.router.postState(kind, payload, corr)
}
func (s *StartupSession) PostReady(ready hostwire.HostReady) error { return s.router.PostReady(ready) }

func (s *StartupSession) handle(kind string, raw json.RawMessage) {
	arrived := time.Now()
	var epoch context.Context
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	if s.deps.Lanes != nil {
		epoch = s.deps.Lanes.requestEpoch()
	}
	tryChat := s.deps.Chat != nil && !s.normalSet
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
	earlyChat := tryChat && startupChatRequest(env)
	s.mu.Lock()
	if s.closed || (s.closing && !closeSafeRequest(env)) || (env.admission != nil && env.admission.ctx.Err() != nil) {
		s.mu.Unlock()
		s.replyFixed(env, seam.CodeCancelled, "The application is closing.")
		return
	}
	owner := startupOwnerFor(env.SchemaVersion)
	normal, ready := s.normal, s.normalSet && !s.held[owner]
	if ready {
		s.mu.Unlock()
		s.router.handleEnvelope(env, normal)
		return
	}
	if env.Kind == KindCommand && env.SchemaVersion == SchemaRecoveryStop {
		s.mu.Unlock()
		s.router.routeStartupRecoveryStop(env, s.deps.StartupRecoveryStop, s.deps.Lanes, "native_startup", arrived)
		return
	}
	if startupDAGRequest(env) {
		s.mu.Unlock()
		s.router.routeStartupDAG(env, Deps{StartupDAG: s.deps.StartupDAG, Endpoint: s.deps.Endpoint, Lanes: s.deps.Lanes}, "native_startup", arrived)
		return
	}
	if startupJobCancelRequest(env) {
		s.mu.Unlock()
		s.router.routeStartupJobCancel(env, Deps{Jobs: s.deps.CommandJobs, Endpoint: s.deps.Endpoint, Lanes: s.deps.Lanes},
			"native_startup", arrived)
		return
	}
	if !s.normalSet && !s.closing && earlyChat {
		s.mu.Unlock()
		s.routeStartupChat(env)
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
		s.router.handleEnvelope(env, s.startupImmediateDeps())
		return
	}
	class := classifyStartup(env)
	if !s.normalSet && class.decision != startupQueue {
		// Before Publish the live-turn and paid-work owners are absent.
		// Answer now so a stop or send never waits behind boot.
		s.mu.Unlock()
		s.answerWithoutQueue(env, class)
		return
	}
	if s.closing {
		s.mu.Unlock()
		s.replyFixed(env, seam.CodeCancelled, "The application is closing before this route is ready.")
		return
	}
	if s.waiting == nil {
		s.waiting = map[StartupOwner][]startupRequest{}
	}
	s.waiting[owner] = append(s.waiting[owner], startupRequest{kind: kind, raw: append(json.RawMessage(nil), raw...), at: time.Now(),
		env: env, owner: owner, control: class.control})
	depth := s.depthLocked()
	reason := class.reason
	if !s.normalSet && reason == "owner_not_ready" {
		reason = "host_starting"
	}
	s.mu.Unlock()
	s.log.Info("startup request queued", "module", string(seam.ModuleBridge), "receipt", true, "correlation_id", env.CorrelationID,
		"schema_version", env.SchemaVersion, "queue_depth", depth, "owner", string(owner), "reason", reason)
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
