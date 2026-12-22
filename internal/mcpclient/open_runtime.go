package mcpclient

import (
	"context"
	"errors"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/sandbox"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// handshakeTimeout bounds one connect's MCP initialize handshake. A first connect that runs out of it is retried
// once (boot_timeout_retry.go).
var handshakeTimeout = 15 * time.Second

// openRuntime opens one session on the server. conversation is empty for the
// server's own connection; a session opened for one conversation's calls
// (conversation_sessions.go) names it, and skips the tool, prompt and resource
// listings, which the server's own connection keeps.
func openRuntime(ctx, ownerCtx context.Context, cfg seam.MCPServerConfig, operationID seam.OpaqueID, generation, revision uint64, log *slog.Logger, changed chan<- *runtimeSession, confiner *sandbox.Confiner, deps requestDeps, conversation seam.OpaqueID) (*runtimeSession, error) {
	if err := validateConfig(cfg); err != nil {
		return nil, err
	}
	if conversation != "" {
		log = log.With("session_conversation", conversation)
	}
	baseCtx, cancel := context.WithCancel(ownerCtx)
	stopOnPrepareCancel := context.AfterFunc(ctx, cancel)
	defer stopOnPrepareCancel()
	obs := newRawObserver()
	moved := deps.mover(cfg.Name)
	obs.moved = moved
	obs.log = log.With("module", "mcp.client", "server", cfg.Name, "generation", generation, "config_revision", revision)
	var runtime atomic.Pointer[runtimeSession]
	requests := newServerRequests(cfg.Name, generation, revision, log, obs, deps)
	options := requests.clientOptions(func(list string) {
		if session := runtime.Load(); session != nil {
			session.listChanged(list)
		}
	})
	// Resource notices and acknowledgements go to the session's subscriptions
	// (subscription_events.go); before the session exists there are none.
	options.ResourceUpdatedHandler = func(_ context.Context, req *mcp.ResourceUpdatedNotificationRequest) {
		if session := runtime.Load(); session != nil {
			session.subs.updated(req)
		}
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "gormlin-mcp-client", Version: "1"}, options)
	requests.attach(client)
	client.AddReceivingMiddleware(acknowledgements(func(uris []string) {
		if session := runtime.Load(); session != nil {
			session.subs.acknowledged(uris)
		}
	}))
	transport, resolved, command, closeTransport, err := makeTransport(ctx, cfg, obs, operationID, generation, revision, log, confiner)
	if err != nil {
		stopOnPrepareCancel()
		cancel()
		return nil, err
	}
	var stderr *stderrTail
	if command != nil {
		stderr, _ = command.Stderr.(*stderrTail)
	}
	// The handshake is bounded, but its context is not cancelled once the
	// handshake succeeds: a transport may open its stream under it (the older
	// SSE transport's event stream is), so it lives as long as the session.
	connectCtx, stop := context.WithCancelCause(baseCtx)
	handshake := time.AfterFunc(handshakeTimeout, func() { stop(context.DeadlineExceeded) })
	connectCtx, auth := observeAuthentication(connectCtx)
	cs, err := client.Connect(connectCtx, transport, nil)
	handshake.Stop()
	if err != nil {
		// Classify while the connect context is live: stop() cancels it, and a
		// cancelled context reads as the caller's cancellation, not a 401 or 403.
		authRequired := isAuthenticationError(authenticationError(connectCtx, auth, err))
		cause := safeCause(err)
		if errors.Is(context.Cause(connectCtx), context.DeadlineExceeded) {
			cause = "timed_out"
		}
		stop(context.Canceled)
		stopOnPrepareCancel()
		cancel()
		if closeTransport != nil {
			closeTransport()
		}
		if authRequired {
			return nil, connectionFailure{cause: "auth_required", stderr: stderrText(stderr)}
		}
		return nil, connectionFailure{cause: cause, stderr: stderrText(stderr)}
	}
	state := cs.InitializeResult()
	version := ""
	if state != nil {
		version = state.ProtocolVersion
	}
	requests.connected(version)
	processID := 0
	if command != nil && command.Process != nil {
		processID = command.Process.Pid
	}
	s := &runtimeSession{client: cs, requests: requests, observer: obs, ctx: baseCtx, cancel: cancel, generation: generation, configRevision: revision, connectedConfig: cloneConfig(cfg), resolvedCommand: resolved, processID: processID, stderr: stderr, protocolVersion: version, closeTransport: closeTransport, changed: changed, serverName: cfg.Name, hidden: hiddenSet(cfg.HiddenTools), offers: newServerOffers(state), done: make(chan struct{}), moved: moved, conversation: conversation}
	s.subs = newSessionSubscriptions(baseCtx, cs, cfg.Name, generation, revision, version, log, deps.resources)
	s.subs.moved = moved
	obs.listen.setHook(s.subs.listenEnded)
	runtime.Store(s)
	go func() { err := cs.Wait(); s.waitEnded(err); s.subs.sessionEnded() }()
	catalogCtx, stopCatalog := context.WithTimeout(baseCtx, 30*time.Second)
	defer stopCatalog()
	if err := s.refreshCatalog(catalogCtx); err != nil {
		if isAuthenticationError(err) {
			s.retire(true)
			return nil, connectionFailure{cause: "auth_required", stderr: stderrText(stderr)}
		}
		if conversation != "" {
			// The server's own connection already warns for a listing that
			// fails. A conversation's session needs its own list only to
			// check a reviewed send's schema, which it then refuses.
			log.Info("mcp client conversation session opened with stale catalog", "module", "mcp.client", "server", cfg.Name,
				"generation", generation, "config_revision", revision, "cause", safeCause(err),
				"effect", "reviewed sends on this conversation's session are refused until its list is read again")
		} else {
			log.Warn("mcp client connected with stale catalog", "module", "mcp.client", "server", cfg.Name, "generation", generation, "config_revision", revision, "cause", safeCause(err), "effect", "MCP tool list may be stale")
		}
	}
	if conversation != "" {
		// Prompts and resources are the server connection's to list.
		if err := ctx.Err(); err != nil {
			s.retire(true)
			return nil, err
		}
		stopOnPrepareCancel()
		return s, nil
	}
	// Prompts and resources are listed once at connect (their counts show on
	// the server's row); a failure leaves that list stale with its cause.
	for i, err := range []error{s.refreshPrompts(catalogCtx), s.refreshResources(catalogCtx)} {
		if err != nil {
			log.Warn("mcp client connected with stale list", "module", "mcp.client", "server", cfg.Name, "generation", generation,
				"config_revision", revision, "list", []string{"prompts", "resources"}[i], "cause", safeCause(err),
				"effect", "the list is read again when an agent asks for it")
		}
	}
	s.logOffers()
	if err := ctx.Err(); err != nil {
		s.retire(true)
		return nil, err
	}
	stopOnPrepareCancel()
	return s, nil
}

func stderrText(t *stderrTail) string {
	if t == nil {
		return ""
	}
	return t.String()
}

func discardLogger() *slog.Logger { return slog.New(slog.NewTextHandler(discardWriter{}, nil)) }
