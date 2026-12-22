package mcpclient

import (
	"context"
	"encoding/json"
	"errors"
	"sync"

	"github.com/google/uuid"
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
	requests        *serverRequests
	observer        *rawObserver
	ctx             context.Context
	cancel          context.CancelFunc
	generation      uint64
	configRevision  uint64
	connectedConfig seam.MCPServerConfig
	catalog         []seam.MCPRemoteTool
	offers          *serverOffers
	subs            *sessionSubscriptions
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
	// Remember matched reviewed launches even if their path later disappears.
	// The live path and version still must pass before an effect is sent.
	reviewedLaunches map[reviewedRouteKey]bool
	// moved pushes mcp.status when this session's tools, lists or subscriptions change (status_push.go).
	moved moveFn
	// waitDone/waitErr/onEnd: the SDK session ended on its own, and the manager's hook for it (session_end.go); under mu.
	waitDone bool
	waitErr  error
	onEnd    func(error)
	// conversation is set on a session opened for one conversation's calls
	// (conversation_sessions.go); onIdle runs, outside mu, each time its last
	// call releases it while it is still in service.
	conversation seam.OpaqueID
	onIdle       func()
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
	idle := !s.retired && s.refs == 0 && s.onIdle != nil
	onIdle := s.onIdle
	s.mu.Unlock()
	if closeNow {
		s.close()
	}
	if idle {
		onIdle()
	}
}

// unused reports whether no call holds the session.
func (s *runtimeSession) unused() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.refs == 0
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

func (s *runtimeSession) readCatalog(ctx context.Context) error {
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
