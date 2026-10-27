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
		Name: ToolName,
		Description: "Your own setup as a Gormlin standing agent, and every other standing agent's. A standing agent has a persona (its soul: who it is, its voice and values), a role (the job it does), and instructions (its operating rules). These live only in Gormlin's configuration and Palace, never in files: do not search the filesystem for them. " +
			"When the operator gives you a persona, role or instructions, apply them with this tool. 1) list: returns your_standing_agent_id (you), the config revision, and each agent's revision. 2) If there is persona or role text, save each as a Palace memory (palace save, database agents, subject like \"<your id> persona\") and note its memory_id. 3) save with top-level expected_revision = list's revision and definition = {standing_agent_id: your id, expected_definition_revision: your agent's revision (0 for a new agent), display_name, enabled: true, instructions: the operating instructions text, palace_sources: {persona: {database: \"agents\", memory_id: N} or null, role: {database: \"agents\", memory_id: N} or null}}. Gormlin captures the exact Palace revision itself; a full {database, memory_id, digest} reference is also accepted. New turns use the saved definition; tell the operator what you saved. " +
			"get uses top-level standing_agent_id and returns one exact definition. save uses definition.standing_agent_id as its only identity field (do not repeat it at the top level). Instead of inline fields, a Palace election sets definition.election to {database,memory_id,expected_updated_at}; create the Palace memory first in the agents database with metadata memory_type=agent_def and Subject exactly equal to standing_agent_id. The memory content is flat TOON, for example: name: \"Clock smoke\"; enabled: true; standing: true; instructions: \"Call clock once and return CHILD-REPORT-OK\". Election captures that exact memory; include no inline display_name, enabled, instructions, model binding, or palace_sources beside election. Current revision comes from list. New work chooses its model at dispatch.",
		InputSchema: json.RawMessage(inputSchema),
	}
}
