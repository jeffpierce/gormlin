// Package notify is the agent tool that sends the operator a notice.
package notify

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/tools"
)

const ToolName = "notify"

const (
	maxTitleRunes   = 80
	maxMessageRunes = 400
)

const inputSchema = `{
  "type":"object",
  "properties":{
    "title":{"type":"string","maxLength":80,"description":"Short headline of the notice."},
    "message":{"type":"string","maxLength":400,"description":"What the operator needs to know."}
  },
  "required":["title","message"],
  "additionalProperties":false
}`

func Definition() tools.ToolDefinition {
	return tools.ToolDefinition{
		Name: ToolName,
		Description: "Send the operator a notice: it appears in the Alerts list and as an OS notification when the operator has that channel on. " +
			"Use it when you need the operator's attention while they may be away, such as finished work or a question that blocks you; " +
			"it is not a reply channel and does not wait for an answer. Notices are rate limited, and a refusal says when to retry.",
		InputSchema: json.RawMessage(inputSchema),
	}
}
