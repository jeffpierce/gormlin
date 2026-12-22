package mcpclient

import (
	"context"
	"log/slog"
	"sort"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/sandbox"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// NewManager creates the one host-owned manager for configured remote servers.
func NewManager(ctx context.Context, log *slog.Logger, confiner *sandbox.Confiner) *Manager {
	if ctx == nil {
		ctx = context.Background()
	}
	managerCtx, cancel := context.WithCancel(ctx)
	if log == nil {
		log = slog.New(slog.NewTextHandler(discardWriter{}, nil))
	}
	m := &Manager{ctx: managerCtx, cancel: cancel, log: log, servers: map[string]*serverEntry{}, changed: make(chan *runtimeSession, 64), confiner: confiner}
	m.sessions = map[*runtimeSession]struct{}{}
	m.resources = newSubscriptionHub(managerCtx, log)
	m.loopDone = make(chan struct{})
	go m.refreshLoop()
	go func() { <-managerCtx.Done(); _ = m.Close() }()
	return m
}

// Manager implements seam.MCPGateway. A server entry owns the desired value;
// each runtime generation owns its own SDK session and observer.
type Manager struct {
	mu        sync.RWMutex
	ctx       context.Context
	cancel    context.CancelFunc
	log       *slog.Logger
	servers   map[string]*serverEntry
	order     []string
	changed   chan *runtimeSession
	closed    bool
	closeOnce sync.Once
	prepWG    sync.WaitGroup
	loopDone  chan struct{}
	sessions  map[*runtimeSession]struct{}
	// callers are the tool calls now getting a session, by conversation
	// (conversation_callers.go).
	callers  map[seam.OpaqueID]*conversationCallers
	closeErr error
	confiner *sandbox.Confiner
	// asks is what a new session needs to answer a server's own requests:
	// the question owner and the default workspace folder (manager_requests.go).
	asksMu sync.Mutex
	asks   askSettings
	// resources is the wanted resource subscriptions and the one port out
	// for their notices (resource_subscriptions.go).
	resources *subscriptionHub
	// status receives mcp.status pushes (status_push.go).
	status                statusSink
	reviewedSends         []ReviewedSendRoute
	uncertainSends        map[reviewedRetryKey]reviewedRetryReceipt
	uncertainSendSequence uint64
}

type serverEntry struct {
	config          seam.MCPServerConfig
	revision        uint64
	runtimeEnabled  bool
	runtimeDisabled bool
	prepareContext  context.Context
	state           string
	cause           string
	stderrTail      string
	observed        time.Time
	gen             uint64
	nextGeneration  uint64
	intent          uint64
	preparing       context.CancelFunc
	current         *runtimeSession
	sessions        map[*runtimeSession]struct{}
	// lanes are the conversations' own sessions on this server
	// (conversation_sessions.go); each is also in sessions.
	lanes map[seam.OpaqueID]*conversationLane
}

var _ seam.MCPGateway = (*Manager)(nil)

// refreshLoop refreshes a session's lists when the server says they changed
// (queueCatalogChange). Once the queue is drained it sweeps the sessions once:
// a notice that arrived while the queue was full left its session dirty but
// unqueued, and is picked up there. Nothing runs while no server reports.
func (m *Manager) refreshLoop() {
	defer close(m.loopDone)
	m.log.Info("mcp client refresh loop started", "module", "mcp.client", "receipt", true, "wakes_on", "a server's list-changed notice")
	for {
		select {
		case <-m.ctx.Done():
			return
		case session := <-m.changed:
			m.refreshChanged(session)
			if len(m.changed) == 0 {
				m.queueCatalogChanges()
			}
		}
	}
}

func (m *Manager) refreshChanged(current *runtimeSession) {
	name := current.serverName
	m.mu.RLock()
	e := m.servers[name]
	// A conversation's session refreshes its own tool list, which a
	// reviewed send checks; its other lists are the server connection's.
	if e == nil || !e.runtimeEnabled || !servesLocked(e, current) {
		m.mu.RUnlock()
		current.clearChanged()
		return
	}
	if !current.acquire() {
		m.mu.RUnlock()
		return
	}
	m.mu.RUnlock()
	defer current.release()
	ctx, cancel := context.WithTimeout(m.ctx, 30*time.Second)
	defer cancel()
	// A session queued only for a prompt or resource notice leaves its tool
	// catalog alone.
	if current.catalogDirty() {
		m.refreshToolCatalog(ctx, current)
	}
	if current.offers != nil && current.conversation == "" {
		current.refreshOffersIfChanged(ctx)
	}
	current.clearChanged()
	current.queueCatalogChange()
}

func (m *Manager) refreshToolCatalog(ctx context.Context, current *runtimeSession) {
	name := current.serverName
	if err := current.refreshCatalog(ctx); err != nil {
		cause := safeCause(err)
		if isAuthenticationError(err) {
			m.markAuthenticationRequired(name, current)
			cause = "auth_required"
			m.log.Info("mcp client authentication required", "module", "mcp.client", "operation_id", seam.NewOpaqueID(),
				"server", name, "generation", current.generation, "decision_point", "authorization",
				"decision", "auth_required", "cause", "http_401_or_403")
		}
		m.log.Warn("mcp client catalog refresh failed", "module", "mcp.client", "server", name, "generation", current.generation, "cause", cause, "effect", "MCP tool list may be stale")
	}
	current.mu.RLock()
	count, stale, epoch, attempted := len(current.catalog), current.catalogStale, current.catalogEpoch, current.catalogAttempt
	current.mu.RUnlock()
	m.log.Info("mcp client catalog refresh observed", "module", "mcp.client", "server", name,
		"generation", current.generation, "config_revision", current.configRevision, "catalog_count", count,
		"catalog_stale", stale, "invalidation_epoch", epoch, "attempted_epoch", attempted, "refresh_again", epoch != attempted)
}

func (m *Manager) markAuthenticationRequired(name string, session *runtimeSession) {
	m.mu.Lock()
	moved := false
	if entry := m.servers[name]; entry != nil && entry.current == session {
		entry.state, entry.cause, entry.observed = "auth_required", authRequiredMessage, time.Now().UTC()
		moved = true
	}
	m.mu.Unlock()
	if moved {
		m.statusMoved(name, "auth_required")
	}
}

func (m *Manager) stateLocked(name string, e *serverEntry) seam.MCPServerState {
	state := seam.MCPServerState{Name: name, Transport: string(e.config.Transport), SavedEnabled: e.config.Enabled, RuntimeEnabled: e.runtimeEnabled, State: e.state, Generation: e.gen, ConfigRevision: e.revision, Cause: e.cause, StderrTail: e.stderrTail, ObservedAt: e.observed.UTC().Format(time.RFC3339Nano)}
	if e.current != nil {
		e.current.mu.RLock()
		state.CatalogCount, state.CatalogStale = len(e.current.catalog), e.current.catalogStale
		if state.Cause == "" && e.current.catalogStale {
			state.Cause = e.current.catalogCause
		}
		state.ResolvedCommand, state.ProcessID, state.ProtocolVersion = e.current.resolvedCommand, e.current.processID, e.current.protocolVersion
		if e.current.stderr != nil {
			state.StderrTail = e.current.stderr.String()
		}
		e.current.mu.RUnlock()
		if e.current.offers != nil {
			e.current.offers.project(&state)
		}
		state.ResourcesSubscribed = e.current.subs.listening()
	}
	state.ConversationSessions = openLanesLocked(e)
	return projectAuthentication(state, e)
}

func cloneConfig(c seam.MCPServerConfig) seam.MCPServerConfig {
	c.Arguments = append([]string(nil), c.Arguments...)
	c.HiddenTools = append([]string(nil), c.HiddenTools...)
	if c.Sandbox != nil {
		value := *c.Sandbox
		c.Sandbox = &value
	}
	if c.Shared != nil {
		value := *c.Shared
		c.Shared = &value
	}
	c.Environment = cloneMap(c.Environment)
	c.EnvironmentFrom = cloneMap(c.EnvironmentFrom)
	c.HeaderEnvironment = cloneMap(c.HeaderEnvironment)
	return c
}
func cloneMap(in map[string]string) map[string]string {
	if in == nil {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
func sortedNames(m map[string]*serverEntry) []string {
	names := make([]string, 0, len(m))
	for name := range m {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

type discardWriter struct{}

func (discardWriter) Write(p []byte) (int, error) { return len(p), nil }
