package mcpclient

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var errConversationEnded = errors.New("the conversation ended before its MCP session was open, so the call was not sent")

// conversationCallers are one conversation's tool calls that are getting a
// session. When the conversation ends they are refused, whatever each is doing:
// a call between two lanes is in no server's list of lanes, and would otherwise
// open a session for a conversation that is over. A conversation that comes
// back later gets a new one of these with its next call.
type conversationCallers struct {
	count int
	ended bool
}

// hasEnded is read under the manager's lock. nil: a call without a conversation.
func (c *conversationCallers) hasEnded() bool { return c != nil && c.ended }

func (m *Manager) enterCall(conversation seam.OpaqueID) *conversationCallers {
	if conversation == "" {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	callers := m.callers[conversation]
	if callers == nil {
		callers = &conversationCallers{}
		if m.callers == nil {
			m.callers = map[seam.OpaqueID]*conversationCallers{}
		}
		m.callers[conversation] = callers
	}
	callers.count++
	return callers
}

func (m *Manager) leaveCall(conversation seam.OpaqueID, callers *conversationCallers) {
	if callers == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if callers.count--; callers.count == 0 && m.callers[conversation] == callers {
		delete(m.callers, conversation)
	}
}

func (m *Manager) endCallersLocked(conversation seam.OpaqueID) {
	if callers := m.callers[conversation]; callers != nil {
		callers.ended = true
		delete(m.callers, conversation)
	}
}
