package seam

// SecurityConfig is the operator's security position, one section of the
// config authority, edited in Admin and applied live. Tools are allowed by
// default (project lead, 2026-11-01): a rule exists only to deny, to ask, or to record
// an "always allow" an operator gave at an Ask card. An agent may also ask on
// its own before an action it judges dangerous or destructive.
type SecurityConfig struct {
	Permissions []PermissionRule `json:"permissions,omitempty"`
	Sandboxes   []AgentSandbox   `json:"sandboxes,omitempty"`
	Egress      []AgentEgress    `json:"egress,omitempty"`
}

// PermissionLevel is the decision a rule or an Ask card gives.
type PermissionLevel string

const (
	// PermissionAsk raises an Ask card before the call.
	PermissionAsk PermissionLevel = "ask"
	// PermissionAlwaysAllow is an Ask card's "Always allow", kept as a rule.
	PermissionAlwaysAllow PermissionLevel = "always_allow"
	// PermissionDeny refuses the call.
	PermissionDeny PermissionLevel = "deny"
	// PermissionAllowConversation is an Ask card's "Allow for this
	// conversation": it lasts until Gormlin stops and is never written to the
	// config, so it never appears in a rule.
	PermissionAllowConversation PermissionLevel = "allow_conversation"
)

// PermissionRule matches a tool call by subject, agent and scope; the most
// specific matching rule wins. "*" matches anything in that position.
type PermissionRule struct {
	// Subject is a tool family, "family.action", "mcp.remote.<server>.<tool>"
	// or "*".
	Subject string `json:"subject"`
	// Agent is a standing agent id, a role name or "*".
	Agent string `json:"agent"`
	// Scope is "path:<absolute path>", "origin:<scheme://host[:port]>",
	// "mcp_server:<name>", "palace_db:<name>" or "*".
	Scope string          `json:"scope"`
	Level PermissionLevel `json:"level"`
	// RealPath is where a path scope that goes through a link led when the rule
	// was saved. The host fills it in, and the rule holds for both places.
	RealPath string `json:"real_path,omitempty"`
	// LaterPaths are the folders the link led to afterwards, for a rule that
	// closes something. The host fills them in, and they stay closed too.
	LaterPaths []string `json:"later_paths,omitempty"`
}

// StoredPaths are the real folders the rule holds for besides its own path.
func (r PermissionRule) StoredPaths() []string {
	if r.RealPath == "" {
		return r.LaterPaths
	}
	return append([]string{r.RealPath}, r.LaterPaths...)
}

// SandboxMode is how an agent's child processes (commands it runs and the
// MCP stdio servers it starts) are confined.
type SandboxMode string

const (
	// SandboxOS confines writes to the workspace and temp folders (lifted at
	// the full tier) and blocks reads of the data root and OS credential
	// stores. It is the default for every agent.
	SandboxOS SandboxMode = "os"
	// SandboxContainer runs commands in a container from Image; the operator
	// opts an agent in.
	SandboxContainer SandboxMode = "container"
)

// AgentSandbox is one agent's sandbox choice; an agent without one is SandboxOS.
type AgentSandbox struct {
	Agent string      `json:"agent"`
	Mode  SandboxMode `json:"mode"`
	// Image is the container image; required for SandboxContainer, empty
	// otherwise.
	Image string `json:"image,omitempty"`
}

// ChildConfinement names the OS confinement a launcher applies while it creates
// a child process. Linux and macOS wrap the executable instead and leave it
// empty; Windows has no wrapper tool, so the launcher builds the child's token.
type ChildConfinement string

const (
	// ConfineLowIntegrity starts the child at Low integrity: it writes only
	// folders labeled Low and cannot read the data root (labeled No-Read-Up).
	ConfineLowIntegrity ChildConfinement = "low_integrity"
	// ConfineRestrictedToken starts the child with a token restricted by its
	// own SIDs plus the Gormlin sandbox SID, which the data root denies.
	ConfineRestrictedToken ChildConfinement = "restricted_token"
	// ConfineProject starts the child in the launch's own process security
	// environment, with a token the user's environment key does not answer.
	ConfineProject ChildConfinement = "project_environment"
)

// EgressMode is how an agent's own network destinations are filtered.
// Destinations the operator configured (MCP servers, provider endpoints) are
// never filtered.
type EgressMode string

const (
	// EgressDefault blocks only link-local and cloud-metadata addresses and
	// Gormlin's own listening ports; loopback and the LAN stay reachable.
	EgressDefault EgressMode = "default"
	// EgressDenyPrivate also blocks loopback and private (LAN) addresses.
	EgressDenyPrivate EgressMode = "deny_private"
	// EgressAllowlist allows only the hosts in Allow.
	EgressAllowlist EgressMode = "allowlist"
)

// AgentEgress is one agent's egress choice; an agent without one is
// EgressDefault.
type AgentEgress struct {
	Agent string     `json:"agent"`
	Mode  EgressMode `json:"mode"`
	// Allow is the host list for EgressAllowlist; empty otherwise.
	Allow []string `json:"allow,omitempty"`
}
