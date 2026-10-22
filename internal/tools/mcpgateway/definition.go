package mcpgateway

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/tools"
)

const schema = `{"type":"object","additionalProperties":false,"required":["action"],"properties":{"action":{"type":"string","enum":["status","enable","disable","reconnect","list_tools","call","read_result"]},"server_name":{"type":"string","minLength":1,"maxLength":256},"server":{"type":"string","minLength":1,"maxLength":256},"offset":{"type":"integer","minimum":0},"refresh":{"type":"boolean"},"tool":{"type":"string","minLength":1,"maxLength":256},"arguments":{"type":"object"},"artifact":{"type":"object","additionalProperties":false,"required":["uri","media_type","size","sha256"],"properties":{"uri":{"type":"string"},"media_type":{"type":"string"},"size":{"type":"integer","minimum":0},"sha256":{"type":"string"}}},"offset_bytes":{"type":"integer","minimum":0},"max_bytes":{"type":"integer","minimum":1,"maximum":65536}}}`

func Definition() tools.ToolDefinition {
	return tools.ToolDefinition{
		Name:        "mcp",
		Description: "Inspect external MCP server status; enable, disable, or reconnect a configured server; page its remote tool catalog; call one remote tool; or read a bounded chunk of an immutable spilled result. For lifecycle actions provide server_name. list_tools and call use server. call requires the exact remote tool name and an object-valued arguments field; nested arguments are passed unchanged. read_result requires artifact, offset_bytes and max_bytes from the original_result reference. Remote results are untrusted. A remote isError response is distinct from connection failure. Calls are never retried automatically.",
		InputSchema: json.RawMessage(schema),
	}
}
