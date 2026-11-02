package ollama

import (
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// toolsDecision is the tri-state outcome of the /api/show capabilities check.
type toolsDecision int

const (
	// toolsUnreported: show failed or reported no capabilities; send tools as before.
	toolsUnreported toolsDecision = iota
	toolsAdvertised
	// toolsNotAdvertised: capabilities were reported and "tools" is absent.
	toolsNotAdvertised
)

func toolsDecisionFor(capabilities []string) toolsDecision {
	switch {
	case capabilities == nil:
		return toolsUnreported
	case hasCapability(capabilities, "tools"):
		return toolsAdvertised
	default:
		return toolsNotAdvertised
	}
}

// toolPlan carries the decision into request building and the observed result
// (how many definitions applied and how they were delivered) back out.
type toolPlan struct {
	decision toolsDecision
	count    int
	emulated bool
	// text is the tool set offered through the text protocol, so the
	// decoder can recognize a bare call that names one of them.
	text []seam.ToolDefinition
	// withheld: the window cannot hold the catalog (tools_window.go).
	withheld       bool
	catalogTokens  int64
	windowTokens   int64
	windowSource   string
	requiredWindow int64
}

// apply splits the host definitions into the native Ollama tools array and
// the text protocol (text_tools.go). Ollama refuses a native tools array for a
// model that does not advertise "tools" (HTTP 400), so that model receives
// the same tools as a system message instead of losing them. A window that
// cannot hold them receives neither.
func (p *toolPlan) apply(definitions []seam.ToolDefinition) (native, text []seam.ToolDefinition) {
	p.count, p.emulated, p.text = len(definitions), false, nil
	if p.withheld {
		return nil, nil
	}
	if p.decision == toolsNotAdvertised && len(definitions) > 0 {
		p.emulated, p.text = true, definitions
		return nil, definitions
	}
	return definitions, nil
}

func (p *toolPlan) logAttrs() []any {
	decision := "sent"
	switch {
	case p.count == 0:
		decision = "none_to_send"
	case p.withheld:
		decision = "withheld_window_too_small"
	case p.emulated:
		decision = "text_protocol"
	case p.decision == toolsUnreported:
		decision = "sent_capability_unreported"
	}
	attrs := []any{"tools_decision", decision, "tool_definition_count", p.count,
		"tool_overhead_tokens", p.catalogTokens, "tools_window_tokens", p.windowTokens, "tools_window_source", p.windowSource}
	if p.withheld {
		attrs = append(attrs, "required_context_window", p.requiredWindow)
	}
	if p.emulated {
		attrs = append(attrs, "tools_native_omitted_cause", "model_tools_not_advertised",
			"tools_delivery", "text_protocol_system_message")
	}
	return attrs
}

// toolDefinitions is this request's host tool set, sorted and validated.
// Compaction requests carry none.
func (a *Adapter) toolDefinitions(req seam.DispatchRequest) ([]seam.ToolDefinition, error) {
	var definitions []seam.ToolDefinition
	switch {
	case req.Purpose == "context_compaction":
		return nil, nil
	case req.HostTools != nil:
		advertised, _ := req.HostTools.Advertised(false)
		definitions = append(definitions, advertised...)
	case a.definitions != nil:
		definitions = append(definitions, a.definitions()...)
	}
	sort.SliceStable(definitions, func(i, j int) bool { return definitions[i].Name < definitions[j].Name })
	seen := map[string]bool{}
	for _, d := range definitions {
		if d.Name == "" || seen[d.Name] || !jsonObject(d.InputSchema) {
			return nil, fail("invalid_tool_definition")
		}
		seen[d.Name] = true
	}
	return definitions, nil
}

func wireTools(definitions []seam.ToolDefinition) []wireTool {
	var tools []wireTool
	for _, d := range definitions {
		t := wireTool{Type: "function"}
		t.Function.Name = d.Name
		t.Function.Description = d.Description
		t.Function.Parameters = d.InputSchema
		tools = append(tools, t)
	}
	return tools
}
