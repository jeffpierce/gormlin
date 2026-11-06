package seam

import "context"

// Schema names of the Microsoft 365 (Teams) MCP preset routes.
const (
	SchemaMS365Status = "gormlin.ms365mcp.status.v1"
	SchemaMS365Action = "gormlin.ms365mcp.action.v1"
)

// MS365Action is what the operator asks of the Teams MCP preset. configure
// installs the pinned server and records the app registration; the others act
// on the server's own sign-in.
type MS365Action string

const (
	MS365ActionConfigure MS365Action = "configure"
	MS365ActionSignIn    MS365Action = "sign_in"
	MS365ActionSignOut   MS365Action = "sign_out"
	MS365ActionVerify    MS365Action = "verify"
)

// MS365ActionRequest carries the non-secret app registration ids for configure.
type MS365ActionRequest struct {
	Action   MS365Action `json:"action"`
	ClientID string      `json:"client_id,omitempty"`
	TenantID string      `json:"tenant_id,omitempty"`
}

// MS365Status is the preset's observed state. Nothing here is a token, a code
// or a cache path's contents; Account is the signed-in user's sign-in name.
type MS365Status struct {
	Installed   bool            `json:"installed"`
	Version     string          `json:"version"`
	ClientID    string          `json:"client_id"`
	TenantID    string          `json:"tenant_id"`
	State       string          `json:"state"` // not_installed | not_configured | signed_out | signed_in | error
	Account     string          `json:"account,omitempty"`
	Cause       string          `json:"cause,omitempty"`
	Scopes      []string        `json:"scopes"`
	CacheDir    string          `json:"cache_dir"`
	Server      MCPServerConfig `json:"server"`
	ObservedAt  string          `json:"observed_at"`
	OperationID string          `json:"operation_id,omitempty"`
}

// MS365Gateway is the host side of the Teams MCP preset.
type MS365Gateway interface {
	Status(context.Context) (MS365Status, error)
	Do(context.Context, MS365ActionRequest) (MS365Status, error)
}
