package conversations

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/tools"
)

const ToolName = "conversations"

const inputSchema = `{
  "type":"object",
  "properties":{
    "action":{"type":"string","enum":["list","archived","archive","unarchive","delete"]},
    "conversation_id":{"type":"string"},
    "cursor":{"type":"string","maxLength":2048,"description":"For list or archived, pass next_cursor from the previous page of that action; omit to start."}
  },
  "required":["action"],
  "additionalProperties":false
}`

func Definition() tools.ToolDefinition {
	return tools.ToolDefinition{
		Name: ToolName,
		Description: "The operator's saved conversations. list returns the active ones (conversation_id, title, created_at, standing agent, whether it is that agent's current Main). " +
			"list returns at most 100 rows; when more=true, pass next_cursor as cursor to continue until more=false. An invalid cursor returns an error; omit cursor to restart. archived returns a page of those moved into transcripts/archive/; pass next_cursor as cursor for the next page. archive and unarchive (conversation_id) move a transcript out of or back into the active list. " +
			"delete (conversation_id) removes the transcript file for good, active or archived; it cannot be undone, so do it only when the operator asked. " +
			"An archive or delete of a conversation with a reply running applies when that reply finishes; when the running reply is this one, the result says applies_after_reply=true and it happens after this reply ends. Archiving or deleting a standing agent's current conversation starts a new current conversation for that agent. Nothing is archived or deleted automatically.",
		InputSchema: json.RawMessage(inputSchema),
	}
}
