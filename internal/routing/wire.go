package routing

import "github.com/jeffpierce/gormlin/internal/seam"

// SchemaPools is the route-pool surface: one schema for the list and auto
// queries, the save, delete and decision-model download commands, and their
// replies.
const SchemaPools = "gormlin.routing.pools.v1"

// PoolsAction names what a route-pool request does. The page sends "list" and
// "auto" as queries and "save", "delete" or "pull_decision_model" as commands.
type PoolsAction string

const (
	PoolsList   PoolsAction = "list"
	PoolsSave   PoolsAction = "save"
	PoolsDelete PoolsAction = "delete"
	// PoolsAuto reads Auto for the account route of RouteModel (an Auto choice).
	PoolsAuto PoolsAction = "auto"
	// PoolsPullDecisionModel is the operator's Download action: it starts
	// pulling the pinned decision model through the local Ollama and replies
	// at once with the decider status; Auto reads report the progress.
	PoolsPullDecisionModel PoolsAction = "pull_decision_model"
)

// PoolsRequest is the request the page sends. Pool is used by save (an empty
// pool_id creates), PoolID by delete, RouteModel by auto.
type PoolsRequest struct {
	Action     PoolsAction            `json:"action"`
	CommandID  seam.OpaqueID          `json:"command_id,omitempty"`
	PoolID     string                 `json:"pool_id,omitempty"`
	Pool       *Pool                  `json:"pool,omitempty"`
	RouteModel *seam.RouteModelIntent `json:"route_model,omitempty"`
}

// PoolsReply carries the full pool list after list, save and delete, Auto
// after auto, and the decider status after pull_decision_model.
type PoolsReply struct {
	SchemaVersion string         `json:"schema_version"`
	CommandID     seam.OpaqueID  `json:"command_id"`
	Pools         []Pool         `json:"pools"`
	Auto          *AutoView      `json:"auto,omitempty"`
	Decider       *DeciderStatus `json:"decider,omitempty"`
}
