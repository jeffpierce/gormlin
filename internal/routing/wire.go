package routing

import "github.com/jeffpierce/gormlin/internal/seam"

// SchemaPools is the route-pool surface: one schema for the list, auto and
// decider queries, the save, delete, vendor-preference and decision-model
// download commands, and their replies.
const SchemaPools = "gormlin.routing.pools.v1"

// PoolsAction names what a route-pool request does. The page sends "list",
// "auto" and "decider" as queries and "save", "delete", "save_vendor_order"
// or "pull_decision_model" as commands.
type PoolsAction string

const (
	PoolsList   PoolsAction = "list"
	PoolsSave   PoolsAction = "save"
	PoolsDelete PoolsAction = "delete"
	// PoolsAuto reads Auto for the account route of RouteModel (an Auto choice).
	PoolsAuto PoolsAction = "auto"
	// PoolsDecider reads the decision model's status alone, for Admin's
	// setup row: ready, or the cause, and the latest download's progress.
	PoolsDecider PoolsAction = "decider"
	// PoolsPullDecisionModel is the operator's Download action: it starts
	// pulling the pinned decision model through the local Ollama and replies
	// at once with the decider status; Auto reads report the progress.
	PoolsPullDecisionModel PoolsAction = "pull_decision_model"
	// PoolsSaveVendorOrder saves the operator's vendor preference for Auto
	// (VendorOrder; empty goes back to the default).
	PoolsSaveVendorOrder PoolsAction = "save_vendor_order"
)

// PoolsRequest is the request the page sends. Pool is used by save (an empty
// pool_id creates), PoolID by delete, RouteModel by auto.
type PoolsRequest struct {
	Action     PoolsAction            `json:"action"`
	CommandID  seam.OpaqueID          `json:"command_id,omitempty"`
	PoolID     string                 `json:"pool_id,omitempty"`
	Pool       *Pool                  `json:"pool,omitempty"`
	RouteModel *seam.RouteModelIntent `json:"route_model,omitempty"`
	// VendorOrder is used by save_vendor_order, most preferred first.
	VendorOrder []string `json:"vendor_order,omitempty"`
}

// PoolsReply carries the full pool list after list, save and delete, Auto
// after auto, and the decider status after decider and pull_decision_model.
type PoolsReply struct {
	SchemaVersion string         `json:"schema_version"`
	CommandID     seam.OpaqueID  `json:"command_id"`
	Pools         []Pool         `json:"pools"`
	Auto          *AutoView      `json:"auto,omitempty"`
	Decider       *DeciderStatus `json:"decider,omitempty"`
	// VendorOrder is the effective vendor preference, after list and
	// save_vendor_order.
	VendorOrder *VendorOrder `json:"vendor_order,omitempty"`
}
