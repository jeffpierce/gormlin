package browser

import "context"

// Secure tabs are invisible to agents: no read, drive, listing or capture. The
// refusal is one stable code and one message so an agent and the operator see
// the same words wherever the guard fires.
const (
	CodeSecureTabAgentRefused = "secure_tab_agent_refused"
	SecureTabAgentRefusal     = "This is a secure tab; agents can't read or drive it."
)

// SecureRefusal is the typed error for an agent action aimed at a secure tab.
func SecureRefusal(action string) *Error {
	return newError(CodeSecureTabAgentRefused, action, SecureTabAgentRefusal, nil)
}

// GuardTarget decides, before any admission or native call, whether action may
// touch its target. tabID is the tab the action names ("" means the active tab).
// A non-nil error refuses the action; Dispatch returns it unchanged.
type GuardTarget func(ctx context.Context, action, tabID string) error
