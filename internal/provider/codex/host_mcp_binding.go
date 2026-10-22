package codex

import (
	"crypto/sha256"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *hostMCPServer) bind(thread string, control *seam.HostToolControl, host *hostDispatch, log *slog.Logger) error {
	if _, err := hostToolSpecs(control); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || thread == "" || s.thread != thread || (s.host != nil && s.host != host) {
		return fmt.Errorf("codex: host MCP endpoint belongs to another thread or operation")
	}
	s.host, s.log = host, log
	s.epoch++
	s.definitions = nil
	if control != nil {
		s.definitions = append([]seam.ToolDefinition(nil), control.Definitions...)
	}
	return nil
}

func (s *hostMCPServer) unbind(host *hostDispatch) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.host == host {
		s.host = nil
	}
}

func (s *hostMCPServer) qualifyThread(thread string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || thread == "" || (s.thread != "" && s.thread != thread) {
		return fmt.Errorf("codex: host MCP endpoint native thread identity changed")
	}
	s.thread = thread
	return nil
}

// Capture at HTTP arrival, before reading the body or waiting for capacity. A
// request never migrates to an executor bound after its arrival.
func (s *hostMCPServer) binding() (*hostDispatch, string, uint64, []seam.ToolDefinition, *slog.Logger) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.host, s.thread, s.epoch, append([]seam.ToolDefinition(nil), s.definitions...), s.log
}

// Keep only transport identity hashes, never arguments or old executors. A
// completed request from an earlier binding cannot execute under its successor.
// These receipts share the endpoint's broker-process lifetime.
func (s *hostMCPServer) claimRequest(session string, id []byte, epoch uint64) bool {
	key := hostMCPRequestKey(session, id)
	s.mu.Lock()
	defer s.mu.Unlock()
	if prior, exists := s.requests[key]; exists {
		return prior.epoch == epoch
	}
	s.requests[key] = &hostMCPReceipt{epoch: epoch}
	return true
}

func hostMCPRequestKey(session string, id []byte) [32]byte {
	return sha256.Sum256(append(append([]byte(session), 0), id...))
}
