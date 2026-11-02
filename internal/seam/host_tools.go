package seam

import "context"

// HostToolControl grants one native dispatch access to the accepted operation's
// existing host executor. Adapters translate wire shape; they never own effects.
// Definitions is a copied, sorted allowlist frozen for this dispatch. Execute
// must honor both its argument context and the operation's cancellation.
// See contracts/catalog/native-host-tools.v1.md.
type HostToolControl struct {
	Definitions []ToolDefinition
	// WaitForOperator is a host-owned execution class, never a tool argument.
	WaitForOperator func(string) bool
	Execute         func(context.Context, ToolCall) (ToolResult, error)
	// HydrateImages returns a detached, transient provider-facing projection of
	// canonical tool-result image and MCP media-object references. Its historical
	// name remains stable; audio/documents/resources use the same detached path.
	// The retained ToolResult must never be replaced with this hydrated copy.
	HydrateImages func(context.Context, ToolResult) (ToolResult, error)
	// SecretInput carries a native secure question directly to the current
	// operator. Its answer is private RPC data, never a persisted tool result.
	SecretInput SecretInputHandler
	// NativeApproval consults the permission authority before the tier answers a
	// provider approval. Nil means no authority is installed.
	NativeApproval NativeApprovalHandler
	// Deferral, when set, splits Definitions into always-loaded tools and tools
	// loaded on demand through the host's tool_search. Nil means every
	// definition is advertised (host_tools_deferral.go).
	Deferral *ToolDeferral
}
