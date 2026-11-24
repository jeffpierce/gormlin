package conversations

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/tools"
)

const ToolName = "conversations"

const inputSchema = `{
  "type":"object",
  "properties":{
    "action":{"type":"string","enum":["main","list","archived","archive","unarchive","delete"]},
    "standing_agent_id":{"type":"string"},
    "conversation_id":{"type":"string"},
    "cursor":{"type":"string","maxLength":2048,"description":"For list or archived, pass next_cursor from the previous page of that action; omit to start."}
  },
  "required":["action"],
  "additionalProperties":false
}`

func Definition() tools.ToolDefinition {
	return tools.ToolDefinition{
		Name: ToolName,
		Description: "The operator's saved conversations. main reads one agent's canonical Main coordinate (standing_agent_id, conversation_id, head_id, generation). Omit standing_agent_id to read your own Main. If no route is set, it returns ERR-AGENT-UNAVAILABLE. " +
			"list returns the active ones (conversation_id, title, created_at, standing agent, whether it is that agent's current Main). " +
			"list returns up to 100 rows; when more=true, pass next_cursor as cursor for the next page. archived pages the archived ones the same way. archive and unarchive (conversation_id) move a transcript out of or back into the active list. " +
			"delete (conversation_id) removes the transcript file for good, active or archived; it cannot be undone, so do it only when the operator asked. " +
			"Archiving or deleting a conversation with a reply running happens when that reply finishes (applies_after_reply=true if it is this one). Archiving or deleting a standing agent's current conversation starts a new current conversation for that agent. Nothing is archived or deleted automatically.",
		InputSchema: json.RawMessage(inputSchema),
	}
}
