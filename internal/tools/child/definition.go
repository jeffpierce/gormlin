package child

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/tools"
)

// The route_model object is the same observed account/route/model choice used
// by Chat. The host qualifies it; the child cannot supply a provider handle.
const childSchema = `{
  "type":"object","properties":{
    "action":{"type":"string","enum":["spawn","status","cancel"]},
    "standing_agent_id":{"type":"string"},
    "route_model":{"type":"object","properties":{
      "account_id":{"type":"string"},"route_instance_id":{"type":"string"},
      "route_type_id":{"type":"string"},"route_generation":{"type":"integer"},
      "credential_reference_id":{"type":"string"},"credential_generation":{"type":"integer"},
      "configuration_revision":{"type":"integer"},"billing_lane_id":{"type":"string"},
      "vendor_model_id":{"type":"string"},"execution_mode":{"type":"string","enum":["ordinary","native_agent"]},
      "observation_id":{"type":"string"},"explicit_unverified":{"type":"boolean"}
    },"required":["account_id","route_instance_id","route_type_id","billing_lane_id",
      "vendor_model_id","execution_mode"],"additionalProperties":false},
    "model_binding_id":{"type":"string"},"title":{"type":"string"},
    "effort":{"type":"string"},
    "input":{"type":"string"},"work_origin_id":{"type":"string"},"operation_id":{"type":"string"}
  },"required":["action"],"additionalProperties":false
}`

func Definition() tools.ToolDefinition {
	return tools.ToolDefinition{
		Name:        "subagent",
		Description: SpawnText,
		InputSchema: json.RawMessage(childSchema),
	}
}

// SpawnFields and StatusFields split the one schema between the spawn_agent
// definition and the jobs spawn_status/spawn_cancel actions (DESIGN 6.7).
var (
	SpawnFields  = []string{"standing_agent_id", "route_model", "model_binding_id", "title", "effort", "input"}
	StatusFields = []string{"work_origin_id", "operation_id"}
)

// SpawnText and StatusText are the model-facing text of the two mounts.
const (
	SpawnText  = "Start a subagent: an independent conversation with the standing agent standing_agent_id, given input as its task (optional title). For work with dependencies, fan-out or fan-in, use dag action=spec_submit instead. Omit route_model to use this conversation's account and model, or pass one from introspect action=list_models. Optional effort is the child's native effort/thinking token (the levels list_models reports for that model, for example low, high or xhigh); omit it for the agent and Admin default. A token the chosen model does not support is refused with the supported levels. The result identifies the spawn; follow it with jobs action=spawn_status. Once a spawn is accepted, check its status instead of spawning again."
	StatusText = "spawn_status (work_origin_id) reads a subagent's current or retained state and result, including archived assignments. A current invocation includes accepted_operation_id for worker_* actions. spawn_cancel (work_origin_id) cancels a subagent that has not started yet, or with operation_id the running one. Both are scoped to this conversation's children, including those from its committed predecessors."
)
