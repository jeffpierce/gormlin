package mcpclient

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/askuser"
)

// Questions is the owner of questions put to the person. An MCP server's
// question goes through the same owner, and the same card, as the agent's
// own question.
type Questions interface {
	WaitMCP(ctx context.Context, id askuser.Identity, requestKey string, request askuser.MCPRequest) (askuser.Reply, error)
}

// requestDeps is what a session needs to answer the requests a server makes
// of Gormlin. questions is read when a question arrives, so an owner
// installed after a session opened still receives it.
type requestDeps struct {
	questions   func() Questions
	consent     func() SamplingConsent
	defaultRoot string
	// resources receives the session's resource notices.
	resources *subscriptionHub
	// moved reports that a server's status moved (status_push.go).
	moved func(server, cause string)
}

type askSettings struct {
	questions Questions
	consent   SamplingConsent
	// bootRoot and configuredRoot give the workspace folder of a conversation
	// that pins none: the Admin > Tools setting, else the folder found at start.
	bootRoot, configuredRoot string
}

func (a askSettings) defaultRoot() string {
	if a.configuredRoot != "" {
		return a.configuredRoot
	}
	return a.bootRoot
}

// SetQuestions installs the owner an MCP server's questions are put through.
// Without one, a server's question is refused with a stated cause.
func (m *Manager) SetQuestions(questions Questions) {
	m.asksMu.Lock()
	m.asks.questions = questions
	m.asksMu.Unlock()
}

// SetSamplingConsent installs the tool-permission authority that asks the
// person before a server runs the agent's model below Full access. Without
// one, such a request is refused there.
func (m *Manager) SetSamplingConsent(consent SamplingConsent) {
	m.asksMu.Lock()
	m.asks.consent = consent
	m.asksMu.Unlock()
}

// SetWorkspaceRoots records the workspace folder a conversation gets when it
// pins none: boot is the folder found at start, configured the Admin > Tools
// setting (empty when unset). Each connected server whose roots came from the
// old value is told the roots changed.
func (m *Manager) SetWorkspaceRoots(boot, configured string) {
	m.asksMu.Lock()
	before := m.asks.defaultRoot()
	m.asks.bootRoot, m.asks.configuredRoot = boot, configured
	after := m.asks.defaultRoot()
	m.asksMu.Unlock()
	if before == after {
		return
	}
	m.mu.RLock()
	sessions := make([]*runtimeSession, 0, len(m.sessions))
	for session := range m.sessions {
		sessions = append(sessions, session)
	}
	m.mu.RUnlock()
	for _, session := range sessions {
		if session.requests != nil {
			session.requests.defaultRootChanged(after)
		}
	}
}

func (m *Manager) requestDeps() requestDeps {
	m.asksMu.Lock()
	defer m.asksMu.Unlock()
	return requestDeps{defaultRoot: m.asks.defaultRoot(), resources: m.resources, moved: m.statusMoved, questions: func() Questions {
		m.asksMu.Lock()
		defer m.asksMu.Unlock()
		return m.asks.questions
	}, consent: func() SamplingConsent {
		m.asksMu.Lock()
		defer m.asksMu.Unlock()
		return m.asks.consent
	}}
}
