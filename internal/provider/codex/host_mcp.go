package codex

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/egress"
	"github.com/jeffpierce/gormlin/internal/provider/codex/managedbroker"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const hostMCPServerName = managedbroker.HostMCPServerName

// codexReasoningSummary is the reasoning-summary setting sent with every
// thread: Codex chooses the fullest summary the model offers.
const codexReasoningSummary = "auto"

// hostToolTimeoutSec stands for "no limit" on a host tool call. Codex applies
// its own default limit to every MCP tool call unless the server sets
// tool_timeout_sec, and that setting requires a number. A host tool call (a
// hold, a wait for a ruling, a long command) runs until it finishes or the
// person or parent agent stops it, so the number is one year.
const hostToolTimeoutSec = 365 * 24 * 60 * 60

// hostMCPServer owns a native thread's HTTP/MCP connection. Its executor binding
// exists only during the currently accepted operation on that exact thread.
type hostMCPServer struct {
	server   *http.Server
	listener net.Listener
	// unregisterPort forgets the listener's port as Gormlin's own on Close.
	unregisterPort func()
	url            string
	path           string
	definitions    []seam.ToolDefinition
	host           *hostDispatch
	thread         string
	mu             sync.RWMutex
	epoch          uint64
	requests       map[[32]byte]*hostMCPReceipt
	log            *slog.Logger
	closeOnce      sync.Once
	closed         bool
	closeErr       error
}

func startHostMCPServer(control *seam.HostToolControl, host *hostDispatch, log *slog.Logger) (*hostMCPServer, error) {
	if control == nil {
		log.Info("codex: thread MCP endpoint omitted", "server", hostMCPServerName, "cause_type", "host_control_missing", "tools", 0)
		return nil, nil
	}
	if len(control.Definitions) == 0 {
		log.Info("codex: thread MCP endpoint omitted", "server", hostMCPServerName, "cause_type", "accepted_catalog_empty", "tools", 0)
		return nil, nil
	}
	if _, err := hostToolSpecs(control); err != nil {
		return nil, err
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("codex: host MCP listener unavailable: %w", err)
	}
	token := make([]byte, 32)
	if _, err := rand.Read(token); err != nil {
		_ = listener.Close()
		return nil, fmt.Errorf("codex: host MCP endpoint identity unavailable")
	}
	path := "/" + base64.RawURLEncoding.EncodeToString(token)
	endpoint := &hostMCPServer{listener: listener, path: path, host: host, log: log,
		definitions: append([]seam.ToolDefinition(nil), control.Definitions...),
		epoch:       1, requests: make(map[[32]byte]*hostMCPReceipt)}
	endpoint.unregisterPort = egress.RegisterListener(listener.Addr()) // Gormlin's own port: agent egress never reaches it
	endpoint.url = fmt.Sprintf("http://127.0.0.1:%d%s", listener.Addr().(*net.TCPAddr).Port, path)
	endpoint.server = &http.Server{Handler: endpoint, ReadHeaderTimeout: 3 * time.Second, MaxHeaderBytes: 16 << 10}
	go func() {
		if serveErr := endpoint.server.Serve(listener); serveErr != nil && serveErr != http.ErrServerClosed {
			log.Error("codex: thread MCP endpoint stopped", "cause_type", "serve_failed", "effect", "host tools unavailable to this Codex thread")
		}
	}()
	log.Info("codex: thread MCP endpoint started", "server", hostMCPServerName, "address", "loopback", "tools", len(endpoint.definitions),
		"tool_timeout_sec", hostToolTimeoutSec, "tool_timeout", "none (one year stands for no limit)")
	return endpoint, nil
}

func (s *hostMCPServer) threadConfig() map[string]any {
	if s == nil {
		return nil
	}
	// This endpoint owns the accepted host-tool catalog for this turn. Codex
	// must not bind the first model request while optional startup grace could
	// omit that catalog. tool_timeout_sec keeps Codex from cutting off a host
	// tool call on its own clock.
	//
	// model_reasoning_summary asks Codex to send the model's reasoning
	// summaries, as the OpenAI API route asks for them on every request;
	// without it the person never sees the model's thinking on this route.
	return map[string]any{"model_reasoning_summary": codexReasoningSummary,
		"mcp_servers": map[string]any{hostMCPServerName: map[string]any{
			"url": s.url, "enabled": true, "required": true,
			"startup_readiness": "connection", "startup_timeout_sec": 8,
			"tool_timeout_sec": hostToolTimeoutSec,
		}}}
}

func (s *hostMCPServer) Close() error {
	if s == nil {
		return nil
	}
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.host = nil
		s.closed = true
		log := s.log
		s.mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if s.unregisterPort != nil {
			s.unregisterPort()
		}
		if err := s.server.Shutdown(ctx); err != nil {
			s.closeErr = s.server.Close()
			log.Warn("codex: thread MCP endpoint cleanup required forced close", "cause_type", "shutdown_failed", "effect", "listener closed forcibly; in-flight requests dropped")
		}
		log.Info("codex: thread MCP endpoint stopped", "server", hostMCPServerName)
	})
	return s.closeErr
}
