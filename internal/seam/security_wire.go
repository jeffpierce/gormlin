package seam

// Schema names of the Admin Security panel's routes. The bridge registers
// them; the generated TypeScript wire layer exports the same strings.
const (
	SchemaPermissionGrants        = "gormlin.permission.grants.v1"
	SchemaPermissionRevoke        = "gormlin.permission.revoke.v1"
	SchemaContainerRuntime        = "gormlin.sandbox.container_runtime.v1"
	SchemaContainerRuntimeRefresh = "gormlin.sandbox.container_runtime_refresh.v1"
)

// PermissionGrant is one in-memory "Allow for this conversation" grant; it
// ends when Gormlin stops.
type PermissionGrant struct {
	ID             string `json:"id"`
	ConversationID string `json:"conversation_id"`
	Agent          string `json:"agent"`
	Subject        string `json:"subject"`
	Scope          string `json:"scope"`
	GrantedAt      string `json:"granted_at"`
}

// PermissionGrantsReply answers both the grant read and a revoke with the
// grants that remain.
type PermissionGrantsReply struct {
	Grants []PermissionGrant `json:"grants"`
}

// PermissionRevokeRequest names the one grant to revoke.
type PermissionRevokeRequest struct {
	GrantID string `json:"grant_id"`
}

// ContainerRuntimeState is one container-runtime detection result. Cause is
// set when the runtime is not Available.
type ContainerRuntimeState struct {
	Runtime   string `json:"runtime"`
	Path      string `json:"path"`
	Version   string `json:"version"`
	Available bool   `json:"available"`
	Cause     string `json:"cause"`
}
