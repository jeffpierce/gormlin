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

// Risk is the reviewed class of a remote MCP tool, shown on its permission
// card. It never decides a call: operator rules and the agent's own asks do.
// Empty for every local tool.
type Risk string

const (
	RiskRead        Risk = "read"
	RiskWrite       Risk = "write"
	RiskDestructive Risk = "destructive"
	// RiskUnreviewed is a remote tool with no reviewed descriptor row.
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
// targets as scope strings, and all of them have to be allowed.
type Request struct {
	Subjects []string
	Agent    string
	Scopes   []string
	Risk     Risk
	// LocalRead checks path rules on both this tool and fs.read. The registry
	// already settled unscoped rules on the tool, not on fs in general.
	LocalRead bool
	// Preview is a bounded, secret-free rendering of the call for the card.
	Preview string
	// Covers, when set, compares a rule's path with one of the call's instead of
	// pathid.Covers: a caller that holds the call's folder open knows better
	// than its path what is in it.
	Covers func(rulePath, callPath string) bool `json:"-"`
	// Reads are the scopes a move takes something from. It can be read where it
	// is put, so the rules on fs.read have to allow it where it is.
	Reads []string
	// Held is decided along with Scopes, by the rules that need the links the
	// call takes away.
	Held []HeldPath
	held *HeldPath // the one a call was narrowed to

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

// Verdict is a decision with its cause. Source is "default", "rule" or "grant".
type Verdict struct {
	Outcome  Outcome
	Source   string
	RuleKey  string
	Reason   string
	Revision uint64
	// Scope is what the decision is about: the scope of the call the rule or
	// grant decided, or every scope that asks. Empty for a call without one.
	Scope string
	// GrantSubject and GrantScope say what a conversation grant or an
	// "Always allow" rule would cover if the operator picks them.
	GrantSubject            string
	GrantScope              string
	conversationBinding     *conversationGrantBinding
	issuerConversationScope string
	noConversationApproval  bool
	// onceOnly is an Ask that only this call can be allowed: a rule needs the
	// link the call takes away.
	onceOnly bool
	// parts are the decisions on each scope of a call with several, in order.
	parts []Verdict
	// askRules are the rules at Ask that made this an Ask, by key, when it is not
	// RuleKey alone: the agent's own and the operator's, accepted and live.
	askRules []string
}

// SubjectChain returns the subjects a call matches, most specific first. An MCP
// remote call is also "mcp.remote.<server>", then "mcp.call" and "mcp". A read
// of a server's own text (its tool list, instructions, prompts and resources)
// is also "mcp.remote.<server>", so a server the agent may not call may not be
// read either.
func SubjectChain(family, action, mcpServer, mcpTool string) []string {
	chain := make([]string, 0, 6)
	switch {
	case family == "mcp" && action == "call" && mcpServer != "" && mcpTool != "":
		chain = append(chain, "mcp.remote."+mcpServer+"."+mcpTool, "mcp.remote."+mcpServer)
	case family == "mcp" && mcpServer != "" && ReadsMCPServerContent(action):
		chain = append(chain, "mcp.remote."+mcpServer)
	}
	return append(chain, family+"."+action, family, "*")
}

// ReadsMCPServerContent reports an mcp action that reads a server's own
// instructions, prompts or resources. A tool list counts: its first page
// carries the server's instructions.
func ReadsMCPServerContent(action string) bool {
	switch action {
	case "list_tools", "read_instructions", "list_prompts", "get_prompt", "list_resources", "list_resource_templates", "read_resource":
		return true
	}
	return false
}

// Grant is one live conversation grant.
type Grant = seam.PermissionGrant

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
