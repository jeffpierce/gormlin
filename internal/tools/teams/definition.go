// Package teams is the agent tool that posts to a Teams channel.
package teams

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/tools"
)

const ToolName = "teams"

const inputSchema = `{
  "type":"object",
  "properties":{
    "channel":{"type":"string","maxLength":256,"description":"The channel name (or id) as the operator named it."},
    "text":{"type":"string","maxLength":8192,"description":"What to post."}
  },
  "required":["channel","text"],
  "additionalProperties":false
}`

func Definition() tools.ToolDefinition {
	return tools.ToolDefinition{
		Name: ToolName,
		Description: "Post text to a Teams channel you are a member of; it appears there as your post and wakes the channel's other members. " +
			"The operator assigns members to channels, so a channel you are not assigned to refuses with the reason. " +
			"Your plain reply to a post that woke you is already posted for you; use this tool only to add a message of your own. " +
			"After a few agent posts in a row with no new operator post the channel stops delivering agent posts and says so there.",
		InputSchema: json.RawMessage(inputSchema),
	}
}
