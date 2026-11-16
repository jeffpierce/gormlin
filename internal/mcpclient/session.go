package mcpclient

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jeffpierce/gormlin/internal/sandbox"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	maxCatalogPages  = 1024
	maxCatalogBytes  = 16 << 20
	maxObservedFrame = 16 << 20
)

type runtimeSession struct {
	client          *mcp.ClientSession
	observer        *rawObserver
	ctx             context.Context
	cancel          context.CancelFunc
	generation      uint64
	configRevision  uint64
	catalog         []seam.MCPRemoteTool
	catalogStale    bool
	catalogCause    string
	hidden          map[string]bool
	resolvedCommand string
	processID       int
	stderr          *stderrTail
	protocolVersion string
	closeTransport  func()
	changed         chan<- *runtimeSession
	serverName      string
	mu              sync.RWMutex
	catalogMu       sync.Mutex
	closeOnce       sync.Once
	done            chan struct{}
	onClose         func()
	refs            int
	retired         bool
	closing         bool
	catalogEpoch    uint64
	catalogAttempt  uint64
	changedPending  bool
}

func (s *runtimeSession) acquire() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.retired {
		return false
	}
	s.refs++
	return true
}
func (s *runtimeSession) release() {
	s.mu.Lock()
	if s.refs > 0 {
		s.refs--
	}
	closeNow := s.retired && s.refs == 0 && !s.closing
	if closeNow {
		s.closing = true
	}
	s.mu.Unlock()
	if closeNow {
		s.close()
	}
}
func (s *runtimeSession) retire(cancelCalls bool) {
	s.mu.Lock()
	if !s.retired {
		s.retired = true
	}
	if cancelCalls {
		s.cancel()
	}
	closeNow := s.refs == 0 && !s.closing
	if closeNow {
		s.closing = true
	}
	s.mu.Unlock()
	if closeNow {
		s.close()
	}
}
func (s *runtimeSession) close() {
	s.closeOnce.Do(func() {
		if s.client != nil {
			_ = s.client.Close()
		}
		if s.closeTransport != nil {
			s.closeTransport()
		}
		s.cancel()
		if s.onClose != nil {
			s.onClose()
		}
		close(s.done)
	})
}

func (s *runtimeSession) refreshCatalog(ctx context.Context) error {
	s.catalogMu.Lock()
	defer s.catalogMu.Unlock()
	s.mu.Lock()
	epoch := s.catalogEpoch
	s.catalogAttempt = epoch
	s.mu.Unlock()
	var next []seam.MCPRemoteTool
	cursor := ""
	seen := map[string]bool{}
	totalBytes := 0
	hiddenCount := 0
	for page := 0; page < maxCatalogPages; page++ {
		token := uuid.NewString()
		params := &mcp.ListToolsParams{Meta: mcp.Meta{"progressToken": token}, Cursor: cursor}
		requestCtx, auth := observeAuthentication(ctx)
		_, sdkErr := mcp.CallCustomMethod[*mcp.ListToolsParams, *mcp.ListToolsResult](requestCtx, s.client, "tools/list", params)
		raw, captured := s.observer.take(token)
		if !captured {
			cause := errors.New("MCP catalog response was not correlated")
			if sdkErr != nil {
				cause = authenticationError(requestCtx, auth, sdkErr)
			}
			s.markCatalogStale(cause)
			return safeError(cause)
		}
		var pageResult struct {
			Tools      []json.RawMessage `json:"tools"`
			NextCursor string            `json:"nextCursor"`
		}
		if err := json.Unmarshal(raw, &pageResult); err != nil || pageResult.Tools == nil {
			s.markCatalogStale(errors.New("malformed catalog page"))
			return errors.New("MCP catalog page is malformed")
		}
		for _, descriptor := range pageResult.Tools {
			var tool struct {
				Name string `json:"name"`
			}
			if json.Unmarshal(descriptor, &tool) != nil || tool.Name == "" {
				s.markCatalogStale(errors.New("malformed catalog descriptor"))
				return errors.New("MCP catalog contains a malformed descriptor")
			}
			if s.hidden[tool.Name] {
				hiddenCount++
				continue
			}
			totalBytes += len(descriptor)
			if totalBytes > maxCatalogBytes {
				s.markCatalogStale(errors.New("catalog exceeds retention bound"))
				return errors.New("MCP catalog exceeds its retention bound")
			}
			next = append(next, seam.MCPRemoteTool{Name: tool.Name, Descriptor: append(json.RawMessage(nil), descriptor...)})
		}
		if pageResult.NextCursor == "" {
			s.mu.Lock()
			s.catalog = next
			if hiddenCount > 0 {
				logHiddenTools(s, hiddenCount, len(next))
			}
			s.catalogStale = s.catalogEpoch != epoch
			if !s.catalogStale {
				s.catalogCause = ""
			}
			s.mu.Unlock()
			return nil
		}
		if seen[pageResult.NextCursor] || pageResult.NextCursor == cursor {
			s.markCatalogStale(errors.New("repeated catalog cursor"))
			return errors.New("MCP catalog repeated a cursor")
		}
		seen[pageResult.NextCursor] = true
		cursor = pageResult.NextCursor
	}
	s.markCatalogStale(errors.New("catalog page bound exceeded"))
	return errors.New("MCP catalog exceeds its page bound")
}

func (s *runtimeSession) markCatalogStale(err error) {
	s.mu.Lock()
	s.catalogStale = true
	s.catalogCause = safeCause(err)
	s.mu.Unlock()
}

func openRuntime(ctx, ownerCtx context.Context, cfg seam.MCPServerConfig, operationID seam.OpaqueID, generation, revision uint64, log *slog.Logger, changed chan<- *runtimeSession, confiner *sandbox.Confiner) (*runtimeSession, error) {
	if err := validateConfig(cfg); err != nil {
		return nil, err
	}
	baseCtx, cancel := context.WithCancel(ownerCtx)
	stopOnPrepareCancel := context.AfterFunc(ctx, cancel)
	defer stopOnPrepareCancel()
	obs := newRawObserver()
	obs.log = log.With("module", "mcp.client", "server", cfg.Name, "generation", generation, "config_revision", revision)
	var runtime atomic.Pointer[runtimeSession]
	client := mcp.NewClient(&mcp.Implementation{Name: "gormlin-mcp-client", Version: "1"}, &mcp.ClientOptions{Logger: discardLogger(), Capabilities: &mcp.ClientCapabilities{}, MultiRoundTrip: &mcp.MultiRoundTripOptions{Disabled: true}, ToolListChangedHandler: func(context.Context, *mcp.ToolListChangedRequest) {
		if session := runtime.Load(); session != nil {
			session.notifyCatalogChanged()
		}
	}})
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
	connectCtx, stop := context.WithTimeout(baseCtx, 15*time.Second)
	connectCtx, auth := observeAuthentication(connectCtx)
	cs, err := client.Connect(connectCtx, transport, nil)
	if err != nil {
		// Classify while the connect context is live: stop() cancels it, and a
		// cancelled context reads as the caller's cancellation, not a 401 or 403.
		authRequired := isAuthenticationError(authenticationError(connectCtx, auth, err))
		stop()
		stopOnPrepareCancel()
		cancel()
		if closeTransport != nil {
			closeTransport()
		}
		if authRequired {
			return nil, connectionFailure{cause: "auth_required", stderr: stderrText(stderr)}
		}
		return nil, connectionFailure{cause: safeCause(err), stderr: stderrText(stderr)}
	}
	stop()
	state := cs.InitializeResult()
	version := ""
	if state != nil {
		version = state.ProtocolVersion
	}
	processID := 0
	if command != nil && command.Process != nil {
		processID = command.Process.Pid
	}
	s := &runtimeSession{client: cs, observer: obs, ctx: baseCtx, cancel: cancel, generation: generation, configRevision: revision, resolvedCommand: resolved, processID: processID, stderr: stderr, protocolVersion: version, closeTransport: closeTransport, changed: changed, serverName: cfg.Name, hidden: hiddenSet(cfg.HiddenTools), done: make(chan struct{})}
	runtime.Store(s)
	catalogCtx, stopCatalog := context.WithTimeout(baseCtx, 30*time.Second)
	defer stopCatalog()
	if err := s.refreshCatalog(catalogCtx); err != nil {
		if isAuthenticationError(err) {
			s.retire(true)
			return nil, connectionFailure{cause: "auth_required", stderr: stderrText(stderr)}
		}
		log.Warn("mcp client connected with stale catalog", "module", "mcp.client", "server", cfg.Name, "generation", generation, "config_revision", revision, "cause", safeCause(err), "effect", "MCP tool list may be stale")
	}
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

func validateCompleteResult(raw json.RawMessage) error {
	var result struct {
		ResultType string          `json:"resultType"`
		Content    json.RawMessage `json:"content"`
		Structured json.RawMessage `json:"structuredContent"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return errors.New("MCP call returned a malformed result")
	}
	if result.ResultType == "input_required" {
		return errors.New("MCP call requires operator input; no input response was supplied")
	}
	if len(result.Content) == 0 || string(result.Content) == "null" {
		if len(result.Structured) == 0 || string(result.Structured) == "null" {
			return errors.New("MCP call returned an incomplete result")
		}
	}
	return nil
}

func discardLogger() *slog.Logger { return slog.New(slog.NewTextHandler(discardWriter{}, nil)) }
