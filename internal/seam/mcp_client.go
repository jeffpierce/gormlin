package seam

import (
	"context"
	"encoding/json"
)

// MCPTransport is how Gormlin reaches an external MCP server.
type MCPTransport string

const (
	MCPTransportStdio          MCPTransport = "stdio"
	MCPTransportStreamableHTTP MCPTransport = "streamable-http"
	MCPTransportSSE            MCPTransport = "sse"
)

// MCPServerConfig is the configuration authority's external-server value.
// Secret-bearing headers/environment are resolved from named host variables.
type MCPServerConfig struct {
	Name                   string            `json:"name"`
	Enabled                bool              `json:"enabled"`
	ReadOnly               bool              `json:"read_only,omitempty"`
	Transport              MCPTransport      `json:"transport"`
	Command                string            `json:"command,omitempty"`
	Arguments              []string          `json:"arguments,omitempty"`
	WorkingDirectory       string            `json:"working_directory,omitempty"`
	URL                    string            `json:"url,omitempty"`
	Environment            map[string]string `json:"environment,omitempty"`
	EnvironmentFrom        map[string]string `json:"environment_from,omitempty"`
	HeaderEnvironment      map[string]string `json:"header_environment,omitempty"`
	BearerTokenEnvironment string            `json:"bearer_token_environment,omitempty"`
	// HiddenTools are remote tool names Gormlin drops from the catalog and
	// refuses to call, for servers that ship tools the host owns (account
	// sign-in and sign-out).
	HiddenTools []string `json:"hidden_tools,omitempty"`
	// Sandbox is how a stdio server's process is confined; nil is SandboxOS.
	Sandbox *MCPSandbox `json:"sandbox,omitempty"`
	// Shared sends every conversation's tool calls through the server's one
	// connection. Off (the default), each conversation that calls the server
	// gets its own session: its own process for stdio, its own MCP session
	// for HTTP. Turn it on for a server that holds something only one copy
	// may hold, such as a signed-in account's token cache or a lock. Nil is
	// not set, which an entry known to need one session (Microsoft 365,
	// internal/ms365mcp) may default to on; a set false is kept as chosen.
	Shared *bool `json:"shared,omitempty"`
}

// SharesSession reports whether every conversation's calls go through the
// server's one connection.
func (c MCPServerConfig) SharesSession() bool { return c.Shared != nil && *c.Shared }

// MCPSandbox is a stdio server's sandbox choice. SandboxOS lifts the write
// limit (the server keeps its own state) and keeps the data root unreadable.
type MCPSandbox struct {
	Mode SandboxMode `json:"mode"`
	// Image is the container image; required for SandboxContainer.
	Image string `json:"image,omitempty"`
}

// MCPServerView never returns literal environment values. Environment is nil
// in its embedded configuration; only their names may be shown to an editor.
// An omitted Environment in an add or edit (MCPServerItemPatch) preserves the
// existing map for the exact server name; an explicit empty map clears it.
type MCPServerView struct {
	MCPServerConfig
	EnvironmentKeys []string `json:"environment_keys,omitempty"`
	URLRedacted     bool     `json:"url_redacted,omitempty"`
}

// MCPServerPatch keeps a redacted URL unchanged unless the operator edits it.
// PreserveURL is command intent and never becomes stored configuration.
type MCPServerPatch struct {
	MCPServerConfig
	PreserveURL bool `json:"preserve_url,omitempty"`
}

type MCPServerState struct {
	Name            string `json:"name"`
	Transport       string `json:"transport"`
	SavedEnabled    bool   `json:"saved_enabled"`
	RuntimeEnabled  bool   `json:"runtime_enabled"`
	State           string `json:"state"`
	Generation      uint64 `json:"generation"`
	ConfigRevision  uint64 `json:"config_revision"`
	CatalogCount    int    `json:"catalog_count"`
	CatalogStale    bool   `json:"catalog_stale"`
	Cause           string `json:"cause,omitempty"`
	StderrTail      string `json:"stderr_tail,omitempty"`
	ObservedAt      string `json:"observed_at"`
	ResolvedCommand string `json:"resolved_command,omitempty"`
	ProcessID       int    `json:"process_id,omitempty"`
	ProtocolVersion string `json:"protocol_version,omitempty"`
	// What the connected server offers besides tools (MCPServerContent): the
	// size of its own instructions, and whether it declares prompts and
	// resources with how many of each its last listing held.
	InstructionsBytes     int  `json:"instructions_bytes,omitempty"`
	OffersPrompts         bool `json:"offers_prompts,omitempty"`
	PromptCount           int  `json:"prompt_count,omitempty"`
	OffersResources       bool `json:"offers_resources,omitempty"`
	ResourceCount         int  `json:"resource_count,omitempty"`
	ResourceTemplateCount int  `json:"resource_template_count,omitempty"`
	// ResourcesSubscribed is how many resource subscriptions the server
	// acknowledged on this generation (heartbeat triggers ask for them).
	ResourcesSubscribed int `json:"resources_subscribed,omitempty"`
	// ConversationSessions is how many conversations hold a session of their
	// own on this server right now (MCPServerConfig.Shared off). The row's
	// other fields describe the server's own connection, which serves the
	// catalog, prompts, resources and shared calls.
	ConversationSessions int `json:"conversation_sessions,omitempty"`
}

type MCPRemoteTool struct {
	Name       string          `json:"name"`
	Descriptor json.RawMessage `json:"descriptor"`
}

// MCPCallResult retains the matched remote result without narrowing its union
// or floating-point decoding of structuredContent. It is untrusted data.
type MCPCallResult struct {
	Server     string          `json:"server"`
	Tool       string          `json:"tool"`
	Generation uint64          `json:"generation"`
	Result     json.RawMessage `json:"result"`
	// Notes are host-authored lines for the call's result, never server
	// content (for example that the server ran the agent's model).
	Notes []string `json:"notes,omitempty"`
}

type MCPStatusReply struct {
	Servers    []MCPServerState `json:"servers"`
	ObservedAt string           `json:"observed_at"`
}

// MCPControlAction is what the operator asks of one server connection.
type MCPControlAction string

const (
	MCPActionEnable    MCPControlAction = "enable"
	MCPActionDisable   MCPControlAction = "disable"
	MCPActionReconnect MCPControlAction = "reconnect"
)

// Schema names of the operator MCP routes.
const (
	SchemaMCPStatus  = "gormlin.mcp.status.v1"
	SchemaMCPControl = "gormlin.mcp.control.v1"
	SchemaMCPCatalog = "gormlin.mcp.catalog.v1"
)

type MCPControlRequest struct {
	Action     MCPControlAction `json:"action"`
	ServerName string           `json:"server_name"`
}

type MCPCatalogRequest struct {
	Server  string `json:"server"`
	Offset  int    `json:"offset"`
	Refresh bool   `json:"refresh,omitempty"`
}

type MCPCatalogPage struct {
	Server        string            `json:"server"`
	ToolCount     int               `json:"tool_count"`
	Offset        int               `json:"offset"`
	ReturnedCount int               `json:"returned_count"`
	CatalogBytes  int               `json:"catalog_bytes"`
	OmittedCount  int               `json:"omitted_count"`
	NextOffset    *int              `json:"next_offset"`
	Truncated     bool              `json:"truncated"`
	Tools         []json.RawMessage `json:"tools"`
}

type MCPGateway interface {
	Status(context.Context) ([]MCPServerState, error)
	Enable(context.Context, string) (MCPServerState, error)
	Disable(context.Context, string) (MCPServerState, error)
	Reconnect(context.Context, string) (MCPServerState, error)
	Catalog(context.Context, string, bool) ([]MCPRemoteTool, error)
	Call(context.Context, string, string, json.RawMessage) (MCPCallResult, error)
	MCPServerContent
}
