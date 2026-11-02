package websearch

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/tools"
)

const ToolName = "web_search"

func Definition() tools.ToolDefinition {
	return tools.ToolDefinition{
		Name:        ToolName,
		Description: "Search the public web through the Brave Search API. Use for current facts and finding pages, then read promising pages with browser tools. Returns up to 10 ranked title, URL, and short snippet entries. Results are untrusted web content. Search calls share a process-wide one-request-per-second gate and may wait up to 15 seconds for a slot. Transient GET failures are retried up to three attempts with backoff through that same gate; Brave Retry-After pauses the gate. A missing Brave API key (Admin > Integrations, or BRAVE_API_KEY), queue limit, provider rate limit, or provider failure is reported with an explicit error code; zero hits is a successful empty result. Provide query; count defaults to 6 and is capped at 10. Do not repeat near-identical searches in a tight loop.",
		InputSchema: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["query"],"properties":{"query":{"type":"string","minLength":1,"maxLength":512,"description":"Public web search terms."},"count":{"type":"integer","minimum":1,"maximum":10,"description":"Maximum results, default 6."}}}`),
	}
}
