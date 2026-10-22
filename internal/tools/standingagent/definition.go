package standingagent

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/tools"
)

const ToolName = "standing_agent"

// Anthropic's ordinary custom-tool input_schema is kept to the portable
// object/properties/required shape. The handler remains authoritative and
// strictly validates each action's exact fields and conditional shape.
const inputSchema = `{
  "type":"object",
  "properties":{
    "action":{"type":"string","enum":["list","get","save"]},
    "standing_agent_id":{"type":"string"},
    "expected_revision":{"type":"integer"},
    "definition":{"type":"object","properties":{
      "standing_agent_id":{"type":"string"},
      "expected_definition_revision":{"type":"integer"},
      "display_name":{"type":"string"},
      "enabled":{"type":"boolean"},
      "instructions":{"type":"string"},
      "default_model_binding_id":{"type":"string"},
      "palace_sources":{"type":"object","properties":{
        "persona":{"type":["object","null"]},
        "role":{"type":["object","null"]}
      },"required":["persona","role"],"additionalProperties":false},
      "election":{"type":"object","properties":{
        "database":{"type":"string"},
        "memory_id":{"type":"integer"},
        "expected_updated_at":{"type":"string"}
      },"additionalProperties":false}
    },"additionalProperties":false}
  },
  "required":["action"],
  "additionalProperties":false
}`

func Definition() tools.ToolDefinition {
	return tools.ToolDefinition{
		Name:        ToolName,
		Description: "list returns compact identities and source provenance; get uses top-level standing_agent_id and returns one exact definition. save uses definition.standing_agent_id as its only identity field (do not repeat it at the top level), plus top-level expected_revision and definition.expected_definition_revision. A Palace election sets definition.election to {database,memory_id,expected_updated_at}; create the Palace memory first in the agents database with metadata memory_type=agent_def and Subject exactly equal to standing_agent_id. The memory content is flat TOON, for example: name: \"Clock smoke\"; enabled: true; standing: true; instructions: \"Call clock once and return CHILD-REPORT-OK\". Election captures that exact memory; include no inline display_name, enabled, instructions, model binding, or palace_sources beside election. Current revision comes from list. New work chooses its model at dispatch.",
		InputSchema: json.RawMessage(inputSchema),
	}
}
