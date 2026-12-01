package artifact

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/tools"
)

func Definition() tools.ToolDefinition {
	return tools.ToolDefinition{Name: "artifact", Description: "Create, update, or get a versioned document artifact shown in the conversation. Kinds: html, svg, markdown, mermaid. Content is UTF-8 text up to 1 MiB. Updates create immutable versions. create needs title, kind, content; update needs id and content, with optional title and kind; get needs id and optional version.", InputSchema: json.RawMessage(`{"type":"object","properties":{"action":{"type":"string","enum":["create","update","get"]},"id":{"type":"string","maxLength":64},"version":{"type":"integer","minimum":1},"title":{"type":"string","maxLength":200},"kind":{"type":"string","enum":["html","svg","markdown","mermaid"]},"content":{"type":"string","maxLength":1048576}},"required":["action"],"additionalProperties":false}`)}
}
