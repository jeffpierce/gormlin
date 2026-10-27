package standingagent

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/tools"
)

const ToolName = "standing_agent"

const inputSchema = `{
  "type":"object",
  "properties":{"action":{"type":"string","enum":["list"]}},
  "required":["action"],
  "additionalProperties":false
}`

func Definition() tools.ToolDefinition {
	return tools.ToolDefinition{
		Name: ToolName,
		Description: "Who you are as a Gormlin standing agent. An agent is three entries in the Palace agents database: a soul (who it is: its voice and values), a role (the job it does) and agent_instructions (its operating rules). " +
			"Its agent_def entry (subject = the agent id) names those three by entry number, plus name, enabled and standing. They live only in the Palace, never in files: never search the filesystem for them. " +
			"list returns your_standing_agent_id and every agent with its agent_def, soul, role and agent_instructions entry numbers. " +
			"To change yourself when the operator gives you a new soul, role or instructions: edit the named entry's content with the palace tool (database agents, that memory_id), or save a new entry and change the number in your agent_def. " +
			"Your next turn reads them as they are. Tell the operator which entry numbers you changed.",
		InputSchema: json.RawMessage(inputSchema),
	}
}
