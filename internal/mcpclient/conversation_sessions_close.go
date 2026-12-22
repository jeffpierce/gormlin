package mcpclient

import "github.com/jeffpierce/gormlin/internal/seam"

// How a conversation's session closes (conversation_sessions.go says when).

// Why a lane was dropped, for the log.
const (
	laneConnectionReplaced = "connection_replaced"
	laneConnectionGone     = "connection_gone"
	laneConversationEnded  = "conversation_ended"
	laneSessionClosed      = "session_closed"
)

// settleLocked lets the calls waiting on the lane go on.
func (l *conversationLane) settleLocked() {
	l.settled = true
	close(l.ready)
}

// dropLaneLocked takes the lane off its server and returns its session for the
// caller to retire once the manager's lock is released. An open still in
// flight is cancelled, and the calls waiting on it go on at once.
func (m *Manager) dropLaneLocked(e *serverEntry, lane *conversationLane, reason string) *runtimeSession {
	if e.lanes[lane.conversation] == lane {
		delete(e.lanes, lane.conversation)
	}
	if lane.idle != nil {
		lane.idle.Stop()
	}
	if !lane.settled {
		lane.dropped = reason
		lane.settleLocked()
		lane.cancelOpen()
	}
	return lane.session
}

// dropLanesLocked drops every lane opened under parent. It runs in the same
// locked step that stops parent being the server's connection, so no call
// waits on a lane of a replaced connection. The caller retires the returned
// sessions with retireAll once the lock is released.
func (m *Manager) dropLanesLocked(e *serverEntry, parent *runtimeSession, reason string) []*runtimeSession {
	var sessions []*runtimeSession
	for _, lane := range e.lanes {
		if lane.parent != parent {
			continue
		}
		if session := m.dropLaneLocked(e, lane, reason); session != nil {
			sessions = append(sessions, session)
		}
	}
	return sessions
}

// retireAll closes the sessions, letting calls in flight finish.
func retireAll(sessions []*runtimeSession) {
	for _, session := range sessions {
		session.retire(false)
	}
}

// laneIdle closes a conversation's session that had no call for
// conversationIdle. A call that acquired it meanwhile keeps it open.
func (m *Manager) laneIdle(e *serverEntry, lane *conversationLane) {
	m.mu.Lock()
	if e.lanes[lane.conversation] != lane || lane.session == nil || !lane.session.unused() {
		m.mu.Unlock()
		return
	}
	session := m.dropLaneLocked(e, lane, laneSessionClosed)
	m.mu.Unlock()
	m.log.Info("mcp client conversation session closed", "module", "mcp.client", "server", session.serverName,
		"conversation_id", lane.conversation, "generation", session.generation, "reason", "idle",
		"idle_after", conversationIdle.String(), "effect", "the conversation's next call to this server opens a fresh session")
	session.retire(false)
}

// laneEnded handles a conversation's session that ended on its own. Only that
// conversation is affected: a call in flight on it fails with its own cause
// (its mcp.call event carries it), and the conversation's next call opens a
// fresh session. The server's row stays as it is. An end the manager asked
// for has already taken the lane off and is left alone.
func (m *Manager) laneEnded(e *serverEntry, lane *conversationLane, waitErr error) {
	session := lane.session
	m.mu.Lock()
	if m.closed || e.lanes[lane.conversation] != lane || session.isRetired() {
		m.mu.Unlock()
		return
	}
	m.dropLaneLocked(e, lane, laneSessionClosed)
	m.mu.Unlock()
	cause := "connection_lost"
	if session.processID != 0 {
		cause = "process_exited"
	}
	m.log.Info("mcp client conversation session ended", "module", "mcp.client", "server", session.serverName,
		"conversation_id", lane.conversation, "generation", session.generation, "config_revision", session.configRevision,
		"cause", cause, "process_id", session.processID, "wait_error", safeCause(waitErr), "stderr_tail", stderrText(session.stderr),
		"effect", "the conversation's next call to this server opens a fresh session")
	session.retire(true)
}

// EndConversation closes every session the conversation holds, on every
// server, and refuses its calls that are still waiting for one. Calls already
// on a session finish first. The host calls it when a
// conversation is archived or deleted, under the store's locks, so it takes
// the sessions out of service and closes them in the background: a stdio
// server can take seconds to exit. Close waits for them.
func (m *Manager) EndConversation(conversation seam.OpaqueID) {
	if conversation == "" {
		return
	}
	m.mu.Lock()
	m.endCallersLocked(conversation)
	var sessions []*runtimeSession
	for _, e := range m.servers {
		if lane := e.lanes[conversation]; lane != nil {
			if session := m.dropLaneLocked(e, lane, laneConversationEnded); session != nil {
				sessions = append(sessions, session)
			}
		}
	}
	m.mu.Unlock()
	for _, session := range sessions {
		m.log.Info("mcp client conversation session closed", "module", "mcp.client", "server", session.serverName,
			"conversation_id", conversation, "generation", session.generation, "reason", "conversation_ended")
		go session.retire(false)
	}
}

// clearLanesLocked forgets every lane of a server whose sessions are being
// retired with the rest of its sessions (Disable, a disabled or removed
// configuration).
func (m *Manager) clearLanesLocked(e *serverEntry) {
	for _, lane := range e.lanes {
		m.dropLaneLocked(e, lane, laneConnectionGone)
	}
}
