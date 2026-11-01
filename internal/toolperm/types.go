// Package toolperm is the one permission authority consulted at the tool
// chokepoint (tools.Registry.Run). Tools are allowed by default. The operator's
// rules (config Security.Permissions) deny, ask, or record an "always allow";
// conversation grants live in memory until Gormlin stops; an Ask raises the
// ask_user card with Allow once / Allow for this conversation / Always allow /
// Deny. The permission tier is decided before this authority and is never
// raised by it.
package toolperm

import (
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Risk is the reviewed class of a remote MCP tool. Empty means the call has no
// risk class (every local tool): only operator rules and the agent's own asks
// apply to it.
type Risk string

const (
	RiskRead        Risk = "read"
	RiskWrite       Risk = "write"
	RiskDestructive Risk = "destructive"
	// RiskUnreviewed is a remote tool with no reviewed descriptor row. It is
	// treated as destructive: an Ask before each call.
	RiskUnreviewed Risk = "unreviewed"
)

// Outcome is the authority's decision on one call.
type Outcome string

const (
	Allow Outcome = "allow"
	Deny  Outcome = "deny"
	Ask   Outcome = "ask"
)

// Request describes one call. Subjects lists every rule subject the call
// matches, most specific first (see SubjectChain); Scopes lists the call's
// targets as scope strings.
type Request struct {
	Subjects []string
	Agent    string
	Scopes   []string
	Risk     Risk
	// Preview is a bounded, secret-free rendering of the call for the card.
	Preview string

	ConversationID string
	OperationID    string
	ToolCallID     string
}

// Subject is the call's own, most specific subject.
func (r Request) Subject() string {
	if len(r.Subjects) == 0 {
		return "*"
	}
	return r.Subjects[0]
}

// Verdict is a decision with its cause. Source is "default", "rule", "grant"
// or "risk".
type Verdict struct {
	Outcome  Outcome
	Source   string
	RuleKey  string
	Reason   string
	Revision uint64
	// GrantSubject and GrantScope say what a conversation grant or an
	// "Always allow" rule would cover if the operator picks them.
	GrantSubject string
	GrantScope   string
	// Grantable is false for risk-driven asks: those ask before each call, so
	// the card offers no conversation grant.
	Grantable bool
}

// SubjectChain returns the subjects a call matches, most specific first. An MCP
// remote call is also "mcp.remote.<server>", then "mcp.call" and "mcp".
func SubjectChain(family, action, mcpServer, mcpTool string) []string {
	chain := make([]string, 0, 6)
	if family == "mcp" && action == "call" && mcpServer != "" && mcpTool != "" {
		chain = append(chain, "mcp.remote."+mcpServer+"."+mcpTool, "mcp.remote."+mcpServer)
	}
	return append(chain, family+"."+action, family, "*")
}

// Grant is one live conversation grant.
type Grant struct {
	ID             string `json:"id"`
	ConversationID string `json:"conversation_id"`
	Agent          string `json:"agent"`
	Subject        string `json:"subject"`
	Scope          string `json:"scope"`
	GrantedAt      string `json:"granted_at"`
}

func agentOrStar(agent string) string {
	if strings.TrimSpace(agent) == "" {
		return "*"
	}
	return agent
}

// levelOrder breaks a specificity tie: deny beats ask beats always_allow.
func levelOrder(level seam.PermissionLevel) int {
	switch level {
	case seam.PermissionDeny:
		return 3
	case seam.PermissionAsk:
		return 2
	default:
		return 1
	}
}
