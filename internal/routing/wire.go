package routing

import "github.com/jeffpierce/gormlin/internal/seam"

// SchemaPools is the Admin route-pool surface: one schema for the list query
// and the save and delete commands, and for their replies.
const SchemaPools = "gormlin.routing.pools.v1"

// PoolsAction names what a route-pool request does. The page sends "list" as a
// query and "save" or "delete" as commands.
type PoolsAction string

const (
	PoolsList   PoolsAction = "list"
	PoolsSave   PoolsAction = "save"
	PoolsDelete PoolsAction = "delete"
)

// PoolsRequest is the request the page sends. Pool is used by save (an empty
// pool_id creates), PoolID by delete.
type PoolsRequest struct {
	Action    PoolsAction   `json:"action"`
	CommandID seam.OpaqueID `json:"command_id,omitempty"`
	PoolID    string        `json:"pool_id,omitempty"`
	Pool      *Pool         `json:"pool,omitempty"`
}

// PoolsReply carries the full pool list after any action.
type PoolsReply struct {
	SchemaVersion string        `json:"schema_version"`
	CommandID     seam.OpaqueID `json:"command_id"`
	Pools         []Pool        `json:"pools"`
}
