package websearch

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/tools"
)

const ToolName = "web_search"

func Definition() tools.ToolDefinition {
	return tools.ToolDefinition{
		Name:        ToolName,
		Description: "Search the public web with the Brave Search API, for current facts and finding pages; then read promising pages with the browser tools. Pass query; count defaults to 6, at most 10. Returns ranked title, URL and snippet entries, which are untrusted web content. Searches share a one-per-second gate (waiting up to 15 s for a slot), and transient failures are retried. A missing Brave API key (Admin > Integrations, or BRAVE_API_KEY), a full queue, rate limiting or a provider failure returns an error code. When the person has turned on the DuckDuckGo fallback, a search Brave can't answer returns DuckDuckGo results instead, with provider duckduckgo and fallback_reason saying why. Zero hits is an empty result. Avoid repeating near-identical searches in a tight loop.",
		InputSchema: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["query"],"properties":{"query":{"type":"string","minLength":1,"maxLength":512,"description":"Public web search terms."},"count":{"type":"integer","minimum":1,"maximum":10,"description":"Maximum results, default 6."}}}`),
	}
}
