package mcpclient

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The manager's side of resource subscriptions: the wanted set (heartbeat
// trigger schedules name it), the one port out for notices, and each want's
// state. Network work happens on each session's own goroutine
// (session_subscriptions.go), never on a caller's.

// resourceUpdateQueue bounds the hand-off between the SDK goroutine that
// receives a notice and the sink.
const resourceUpdateQueue = 256

// dropWarnEvery gates the warning a full hand-off queue logs.
const dropWarnEvery = 10 * time.Second

type subscriptionHub struct {
	mu    sync.Mutex
	wants []seam.MCPResourceWant
	sink  func(seam.MCPResourceUpdate)
	queue chan seam.MCPResourceUpdate
	log   *slog.Logger

	dropMu     sync.Mutex
	dropLast   time.Time
	suppressed int
}

func newSubscriptionHub(ctx context.Context, log *slog.Logger) *subscriptionHub {
	h := &subscriptionHub{queue: make(chan seam.MCPResourceUpdate, resourceUpdateQueue), log: log}
	go h.deliver(ctx)
	return h
}

// SetResourceUpdateSink installs the one receiver of resource notices. It is
// called on the manager's delivery goroutine, one notice at a time; a slow
// sink fills the bounded queue and later notices are dropped with a warning.
func (m *Manager) SetResourceUpdateSink(sink func(seam.MCPResourceUpdate)) {
	m.resources.mu.Lock()
	m.resources.sink = sink
	m.resources.mu.Unlock()
	m.log.Info("mcp client resource update sink set", "module", "mcp.client", "receipt", true, "installed", sink != nil,
		"queue_capacity", resourceUpdateQueue)
}

// SetResourceWants replaces the wanted set and reconciles every live session
// against it. It returns without waiting on any server.
func (m *Manager) SetResourceWants(wants []seam.MCPResourceWant) {
	clean := make([]seam.MCPResourceWant, 0, len(wants))
	seen := map[seam.MCPResourceWant]bool{}
	servers := map[string]bool{}
	for _, w := range wants {
		if w.Server == "" || w.URI == "" || seen[w] {
			continue
		}
		seen[w] = true
		servers[w.Server] = true
		clean = append(clean, w)
	}
	m.resources.mu.Lock()
	m.resources.wants = clean
	m.resources.mu.Unlock()
	m.log.Info("mcp client resource wants set", "module", "mcp.client", "receipt", true, "wants", len(clean),
		"servers", len(servers), "ignored", len(wants)-len(clean))
	m.mu.RLock()
	sessions := map[string]*runtimeSession{}
	for name, e := range m.servers {
		if e.runtimeEnabled && e.current != nil {
			sessions[name] = e.current
		}
	}
	m.mu.RUnlock()
	for name, session := range sessions {
		session.subs.want(m.resources.urisFor(name))
	}
	// A wanted pair with no session, or one dropped from a session, changes what ResourceSubscriptions
	// (the heartbeat's Listening) answers without any session event.
	m.statusMoved("", "resource_wants_set")
}

// reconcileSession hands a session that just opened the uris wanted of its
// server.
func (m *Manager) reconcileSession(name string, session *runtimeSession) {
	session.subs.want(m.resources.urisFor(name))
}

func (h *subscriptionHub) urisFor(server string) []string {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	var uris []string
	for _, w := range h.wants {
		if w.Server == server {
			uris = append(uris, w.URI)
		}
	}
	return uris
}

// ResourceSubscriptions is the client's account of every wanted subscription,
// in the order the wants were given.
func (m *Manager) ResourceSubscriptions() []seam.MCPResourceSubscriptionState {
	m.resources.mu.Lock()
	wants := append([]seam.MCPResourceWant(nil), m.resources.wants...)
	m.resources.mu.Unlock()
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]seam.MCPResourceSubscriptionState, 0, len(wants))
	for _, w := range wants {
		out = append(out, m.subscriptionStateLocked(w))
	}
	return out
}

func (m *Manager) subscriptionStateLocked(w seam.MCPResourceWant) seam.MCPResourceSubscriptionState {
	st := seam.MCPResourceSubscriptionState{Server: w.Server, URI: w.URI, State: seam.MCPSubscriptionNotListening}
	e := m.servers[w.Server]
	switch {
	case e == nil:
		st.Cause, st.ObservedAt = seam.MCPSubscriptionCauseNotConfigured, time.Now().UTC()
	// A server enabled for this run only (saved disabled, runtime enabled) is
	// live: SetResourceWants subscribes on runtimeEnabled, so the state must
	// read the same field. Seen live 2026-11-22: the panel said "turned off"
	// while the subscription was acknowledged and notices were arriving.
	case e.runtimeDisabled || (!e.config.Enabled && !e.runtimeEnabled):
		st.Cause, st.Generation, st.ObservedAt = seam.MCPSubscriptionCauseDisabled, e.gen, e.observed.UTC()
	case !e.runtimeEnabled || e.current == nil || e.current.subs == nil:
		st.Cause, st.Generation, st.ObservedAt = seam.MCPSubscriptionCauseDisconnected, e.gen, e.observed.UTC()
	default:
		st = e.current.subs.stateOf(w)
		// A listen that ended or was refused while the server's row says it
		// could not be reached again is a lost server, not only a lost listen.
		if st.State == seam.MCPSubscriptionNotListening && st.Cause != seam.MCPSubscriptionCauseNotOffered &&
			(e.state == "failed" || e.state == "auth_required") {
			st.Cause = seam.MCPSubscriptionCauseDisconnected
		}
	}
	return st
}

// offer queues one notice for the sink without blocking: "queued", "dropped"
// when the queue is full, "no_sink" when none is installed.
func (h *subscriptionHub) offer(update seam.MCPResourceUpdate) (string, int) {
	if h == nil {
		return "no_sink", 0
	}
	h.mu.Lock()
	installed := h.sink != nil
	h.mu.Unlock()
	if !installed {
		return "no_sink", len(h.queue)
	}
	select {
	case h.queue <- update:
		return "queued", len(h.queue)
	default:
		return "dropped", len(h.queue)
	}
}

// warnDropped logs a dropped notice at most once per dropWarnEvery, with how
// many were dropped unlogged since the last warning.
func (h *subscriptionHub) warnDropped(log *slog.Logger, fields []any) {
	now := time.Now()
	h.dropMu.Lock()
	if !h.dropLast.IsZero() && now.Sub(h.dropLast) < dropWarnEvery {
		h.suppressed++
		h.dropMu.Unlock()
		return
	}
	suppressed := h.suppressed
	h.suppressed, h.dropLast = 0, now
	h.dropMu.Unlock()
	log.Warn("mcp client resource updated", append(fields, "cause", "queue_full", "dropped_unlogged_since_last", suppressed,
		"effect", "this notice will not wake its schedule")...)
}

func (h *subscriptionHub) deliver(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case update := <-h.queue:
			h.mu.Lock()
			sink := h.sink
			h.mu.Unlock()
			if sink != nil {
				h.call(sink, update)
			}
		}
	}
}

func (h *subscriptionHub) call(sink func(seam.MCPResourceUpdate), update seam.MCPResourceUpdate) {
	defer func() {
		if r := recover(); r != nil {
			h.log.Error("mcp client resource update sink panicked", "module", "mcp.client", "server", update.Server,
				"generation", update.Generation, "panic", fmt.Sprint(r))
		}
	}()
	sink(update)
}
