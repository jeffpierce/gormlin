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
	SpawnFields  = []string{"standing_agent_id", "route_model", "model_binding_id", "title", "input"}
	StatusFields = []string{"work_origin_id", "operation_id"}
)

// SpawnText and StatusText are the model-facing text of the two mounts.
const (
	SpawnText  = "Spawn an independently executed subagent conversation. For a job with sequencing, dependencies, fan-out or fan-in, use the Jobs system: dag action=spec_submit. Background exec commands are separate from the Jobs system. Parent and producer come from this accepted tool call, never a selected tab. Requires standing_agent_id and input. Omit route_model to use this accepted parent's account/route/payer/model/mode; or supply an explicit route_model choice from introspect action=list_models. The host refreshes configuration, credential generations and observation metadata internally; missing inventory never prohibits a named model. model_binding_id is accepted only for historical binding-based parents. The result's operation_id is a subagent-origin receipt, not a provider invocation: read the subagent with jobs action=spawn_status. Never repeatedly spawn to retry an uncertain or accepted subagent."
	StatusText = "spawn_status reads a subagent's retained execution/result/source coordinates (work_origin_id) and exposes accepted_operation_id only after actual provider admission; use that exact accepted ID for the worker_* actions. spawn_cancel requires work_origin_id; without operation_id it stops an unadmitted subagent, and with the exact operation_id it requests cancellation of that invocation. Both address only subagents of this parent conversation."
)
