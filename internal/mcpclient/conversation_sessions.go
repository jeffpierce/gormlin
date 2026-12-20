package mcpclient

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// Conversation sessions.
//
// An MCP session holds state: whatever the server keeps for its client, and
// the cancellations, progress, questions and roots that travel on it. When
// every conversation's calls share the server's one session, one
// conversation's state is every conversation's state. So, unless the server is
// marked Shared, each conversation that calls a server gets a session of its
// own: a stdio server starts one process per conversation, and an HTTP server
// gets one MCP session per conversation on the same URL.
//
// The server's own connection (serverEntry.current) stays as it is. It still
// serves the catalog, prompts, resources, resource subscriptions, the Admin
// row, and calls that carry no conversation or go to a Shared server. A
// conversation's session is opened from that connection's configuration and
// lives under it:
//   - it opens on the conversation's first call to the server;
//   - it closes when the conversation ends (EndConversation), after
//     conversationIdle with no call, when the server's connection is replaced,
//     disabled or removed, or when the manager closes;
//   - when it ends on its own (the process exited, the stream closed), only
//     that conversation's calls are affected, and its next call opens a fresh
//     session. The server's row is not marked failed.

// conversationIdle is how long a conversation's session stays open with no
// call before it is closed. It guards against processes left by
// conversations that ended without EndConversation; a conversation that comes
// back later gets a fresh session.
var conversationIdle = 30 * time.Minute

// conversationLane is one conversation's session on one server. ready is
// closed once the open has finished; session or err is set then.
type conversationLane struct {
	conversation seam.OpaqueID
	parent       *runtimeSession
	ready        chan struct{}
	session      *runtimeSession
	err          error
	idle         *time.Timer
}

// conversationOf is the conversation a tool call runs in: the target
// conversation of the operation, or the conversation the operation was
// accepted from.
func conversationOf(execution tools.ExecutionContext) seam.OpaqueID {
	if execution.ConversationTarget.ConversationID != "" {
		return execution.ConversationTarget.ConversationID
	}
	if execution.AcceptedOrigin != nil {
		return execution.AcceptedOrigin.ConversationID
	}
	return ""
}

// acquireForCall returns the session a tool call goes to, acquired: the
// conversation's own session, or the server's own connection when the server
// is Shared or the call carries no conversation.
func (m *Manager) acquireForCall(ctx context.Context, name string) (*runtimeSession, error) {
	conversation := conversationOf(tools.ExecutionContextFrom(ctx))
	for {
		m.mu.Lock()
		e := m.servers[name]
		if e == nil {
			m.mu.Unlock()
			return m.acquire(name) // the same refusal, with the valid names
		}
		if !e.runtimeEnabled || e.current == nil {
			m.mu.Unlock()
			return nil, errors.New("MCP server is not runtime-enabled")
		}
		parent := e.current
		if conversation == "" || e.config.Shared {
			if !parent.acquire() {
				m.mu.Unlock()
				return nil, errors.New("MCP server connection is closing")
			}
			m.mu.Unlock()
			return parent, nil
		}
		lane := e.lanes[conversation]
		var stale *runtimeSession
		if lane != nil && lane.parent != parent {
			stale = m.dropLaneLocked(e, lane)
			lane = nil
		}
		opener := lane == nil
		if opener {
			lane = &conversationLane{conversation: conversation, parent: parent, ready: make(chan struct{})}
			if e.lanes == nil {
				e.lanes = map[seam.OpaqueID]*conversationLane{}
			}
			e.lanes[conversation] = lane
			// Close waits for an open in flight, as for a preparation.
			m.prepWG.Add(1)
		}
		m.mu.Unlock()
		if stale != nil {
			stale.retire(false)
		}
		if opener {
			go m.openLane(newOperationID(ctx), e, lane)
		}
		select {
		case <-lane.ready:
		case <-ctx.Done():
			return nil, context.Cause(ctx)
		}
		if lane.err != nil {
			return nil, lane.err
		}
		m.mu.Lock()
		if e.lanes[conversation] == lane && lane.session.acquire() {
			lane.idle.Stop()
			m.mu.Unlock()
			return lane.session, nil
		}
		// The session closed or was replaced between its open and this
		// call; the next pass finds the current one or opens a new one.
		if e.lanes[conversation] == lane {
			delete(e.lanes, conversation)
		}
		m.mu.Unlock()
	}
}

// openLane opens a conversation's session from its parent's configuration and
// publishes the result to every call waiting on it. A failed open leaves no
// lane behind, so the conversation's next call tries again.
func (m *Manager) openLane(operationID seam.OpaqueID, e *serverEntry, lane *conversationLane) {
	defer m.prepWG.Done()
	parent := lane.parent
	cfg := cloneConfig(parent.connectedConfig)
	// The open belongs to the server's connection, not to the call that
	// started it: other calls of the conversation may be waiting on it.
	// It stops if that connection is retired meanwhile.
	session, err := openRuntime(parent.ctx, m.ctx, cfg, operationID, parent.generation, parent.configRevision,
		m.log, m.changed, m.confiner, m.requestDeps(), lane.conversation)
	if err == nil {
		session.reviewedLaunches = cloneReviewedLaunches(parent.reviewedLaunches)
	}
	m.mu.Lock()
	adopted := err == nil && !m.closed && e.lanes[lane.conversation] == lane && e.current == parent && parent.ctx.Err() == nil
	switch {
	case err != nil:
		cause, stderr := failureDetails(err)
		lane.err = &laneOpenFailure{cause: cause, stderr: stderr,
			err: fmt.Errorf("MCP server %q could not open a session for this conversation: %s", cfg.Name, cause)}
	case !adopted:
		lane.err = errors.New("MCP server connection is closing")
	default:
		lane.session = session
		// Armed now: a lane whose waiting calls all gave up still closes.
		// Each acquire stops it and each last release arms it again.
		lane.idle = time.AfterFunc(conversationIdle, func() { m.laneIdle(e, lane) })
		session.mu.Lock()
		session.onIdle = func() { lane.idle.Reset(conversationIdle) }
		session.mu.Unlock()
		session.onClose = func() { m.forgetSession(e, session) }
		m.sessions[session] = struct{}{}
		e.sessions[session] = struct{}{}
	}
	if lane.err != nil && e.lanes[lane.conversation] == lane {
		delete(e.lanes, lane.conversation)
	}
	m.mu.Unlock()
	close(lane.ready)
	if err == nil && !adopted {
		session.retire(true)
		return
	}
	if err != nil {
		return
	}
	m.log.Info("mcp client conversation session opened", "module", "mcp.client", "server", cfg.Name,
		"conversation_id", lane.conversation, "generation", parent.generation, "config_revision", parent.configRevision,
		"transport", cfg.Transport, "process_id", session.processID, "protocol_version", session.protocolVersion)
	// From here an end the manager did not ask for is that conversation's alone.
	if ended, endErr := session.watchEnd(func(endErr error) { m.laneEnded(e, lane, endErr) }); ended {
		m.laneEnded(e, lane, endErr)
	}
}

// laneOpenFailure is a conversation session that could not be opened, with
// the connection's own cause.
type laneOpenFailure struct {
	err    error
	cause  string
	stderr string
}

func (f *laneOpenFailure) Error() string { return f.err.Error() }

// dropLaneLocked takes the lane off its server and returns its session for the
// caller to retire once the manager's lock is released.
func (m *Manager) dropLaneLocked(e *serverEntry, lane *conversationLane) *runtimeSession {
	if e.lanes[lane.conversation] == lane {
		delete(e.lanes, lane.conversation)
	}
	if lane.idle != nil {
		lane.idle.Stop()
	}
	return lane.session
}

// dropLanesOf retires every conversation session opened under parent, letting
// calls in flight finish. It runs when parent stops being the server's
// connection.
func (m *Manager) dropLanesOf(e *serverEntry, parent *runtimeSession) {
	m.mu.Lock()
	var sessions []*runtimeSession
	for _, lane := range e.lanes {
		if lane.parent != parent {
			continue
		}
		if session := m.dropLaneLocked(e, lane); session != nil {
			sessions = append(sessions, session)
		}
	}
	m.mu.Unlock()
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
	session := m.dropLaneLocked(e, lane)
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
	m.dropLaneLocked(e, lane)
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
// server. Calls still in flight finish first. The host calls it when a
// conversation is archived or deleted.
func (m *Manager) EndConversation(conversation seam.OpaqueID) {
	if conversation == "" {
		return
	}
	m.mu.Lock()
	var sessions []*runtimeSession
	for _, e := range m.servers {
		if lane := e.lanes[conversation]; lane != nil {
			if session := m.dropLaneLocked(e, lane); session != nil {
				sessions = append(sessions, session)
			}
		}
	}
	m.mu.Unlock()
	for _, session := range sessions {
		m.log.Info("mcp client conversation session closed", "module", "mcp.client", "server", session.serverName,
			"conversation_id", conversation, "generation", session.generation, "reason", "conversation_ended")
		session.retire(false)
	}
}

// clearLanesLocked forgets every lane of a server whose sessions are being
// retired with the rest of its sessions (Disable, a disabled or removed
// configuration).
func clearLanesLocked(e *serverEntry) {
	for _, lane := range e.lanes {
		if lane.idle != nil {
			lane.idle.Stop()
		}
	}
	e.lanes = nil
}

// servesLocked reports whether s serves the server now: it is the server's
// connection, or a session that connection opened for a conversation that
// still holds it.
func servesLocked(e *serverEntry, s *runtimeSession) bool {
	if e == nil || e.current == nil {
		return false
	}
	if e.current == s {
		return true
	}
	if s.conversation == "" {
		return false
	}
	lane := e.lanes[s.conversation]
	return lane != nil && lane.session == s && lane.parent == e.current
}

// openLanesLocked counts the conversations holding a session on the server.
func openLanesLocked(e *serverEntry) int {
	count := 0
	for _, lane := range e.lanes {
		if lane.session != nil {
			count++
		}
	}
	return count
}

func cloneReviewedLaunches(in map[reviewedRouteKey]bool) map[reviewedRouteKey]bool {
	if in == nil {
		return nil
	}
	out := make(map[reviewedRouteKey]bool, len(in))
	for key, value := range in {
		out[key] = value
	}
	return out
}
