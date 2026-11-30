package mcpclient

import (
	"time"
)

// A connected server whose session ends on its own (the stdio child exited, the
// stream closed, the transport failed) is no longer connected. The SDK's Wait
// returns when that happens; the manager then marks the server's entry failed
// with the cause and pushes mcp.status, so Admin > External MCP servers shows
// it at once. It does not reconnect: Reconnect and Enable do that.
//
// An end the manager asked for (Disable, a replaced generation, Close, a
// removed server) has already retired the session or detached it from its
// entry, and is left alone.

// watchEnd installs the manager's hook for this session's end. If the session
// already ended it returns that and its error instead, and the caller runs the
// hook itself: the end can come before the manager has adopted the session.
func (s *runtimeSession) watchEnd(hook func(error)) (ended bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.waitDone {
		return true, s.waitErr
	}
	s.onEnd = hook
	return false, nil
}

// waitEnded records the end (called once, from the goroutine blocked in Wait)
// and runs the manager's hook if one is installed.
func (s *runtimeSession) waitEnded(err error) {
	s.mu.Lock()
	s.waitDone, s.waitErr = true, err
	hook := s.onEnd
	s.mu.Unlock()
	if hook != nil {
		hook(err)
	}
}

// lostCause is why the session ended on its own, or "" when it did not.
func (s *runtimeSession) lostCause() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.lost
}

func (s *runtimeSession) isRetired() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.retired
}

// sessionEnded marks the entry failed when its current session ended without
// being retired. Idempotent: the second call finds the entry already detached.
func (m *Manager) sessionEnded(entry *serverEntry, session *runtimeSession, waitErr error) {
	name := session.serverName
	m.mu.Lock()
	if m.closed || m.servers[name] != entry || entry.current != session || session.isRetired() {
		m.mu.Unlock()
		return
	}
	cause := "connection_lost"
	if session.processID != 0 {
		cause = "process_exited"
	}
	entry.current, entry.runtimeEnabled = nil, false
	// A newer connect in flight owns the displayed state; it ends in connected or failed on its own.
	if entry.preparing == nil {
		entry.state, entry.cause, entry.observed = "failed", cause, time.Now().UTC()
		entry.stderrTail = stderrText(session.stderr)
	}
	m.mu.Unlock()
	m.statusMoved(name, "session_ended_unexpectedly")
	m.log.Warn("mcp client session ended unexpectedly", "module", "mcp.client", "server", name, "generation", session.generation,
		"config_revision", session.configRevision, "cause", cause, "process_id", session.processID, "wait_error", safeCause(waitErr),
		"reconnecting", false, "effect", "MCP server unavailable until Reconnect or Enable")
	session.mu.Lock()
	session.lost = cause
	session.mu.Unlock()
	session.retire(true)
}
