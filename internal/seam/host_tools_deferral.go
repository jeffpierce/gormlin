package seam

// ToolDeferral is the deferred-loading split of one dispatch's host tools
// (DESIGN 6.7: deferred loading is whole-definition only). Definitions of the
// owning HostToolControl stay the full admitted catalog; this says which of
// them wait for tool_search and which the model has already loaded this turn.
type ToolDeferral struct {
	// Search is the host-owned tool_search definition, always advertised.
	Search ToolDefinition
	// Deferred names the definitions that are not advertised until loaded.
	Deferred map[string]bool
	// Loaded returns the deferred names loaded so far in this operation.
	Loaded func() map[string]bool
}

// DeferredToolsTurn records, on the operation's committed result, which tools
// the model had: the always-loaded set, the deferred ones it loaded through
// tool_search, and the deferred ones it never loaded.
type DeferredToolsTurn struct {
	AlwaysLoaded       []string          `json:"always_loaded"`
	InitiallyLoaded    []string          `json:"initially_loaded,omitempty"`
	InitialLoadReasons map[string]string `json:"initial_load_reasons,omitempty"`
	Loaded             []string          `json:"loaded"`
	NotLoaded          []string          `json:"not_loaded"`
}

// Advertised returns the definitions a provider request carries.
//
// native is true for a route with provider-side deferred loading (Anthropic
// defer_loading): it receives the whole catalog, always-loaded tools first,
// plus Search, and deferred names for it to mark. Any other route receives only
// the always-loaded tools, the tools loaded so far, and Search, and deferred is
// nil. With no Deferral every definition is returned unchanged.
func (h *HostToolControl) Advertised(native bool) (definitions []ToolDefinition, deferred map[string]bool) {
	if h == nil {
		return nil, nil
	}
	d := h.Deferral
	if d == nil {
		return h.Definitions, nil
	}
	loaded := d.Loaded()
	eager := make([]ToolDefinition, 0, len(h.Definitions)+1)
	var waiting []ToolDefinition
	for _, def := range h.Definitions {
		switch {
		case !d.Deferred[def.Name]:
			eager = append(eager, def)
		case native:
			waiting = append(waiting, def)
		case loaded[def.Name]:
			eager = append(eager, def)
		}
	}
	eager = append(eager, d.Search)
	if !native {
		return eager, nil
	}
	deferred = make(map[string]bool, len(waiting))
	for _, def := range waiting {
		deferred[def.Name] = true
	}
	return append(eager, waiting...), deferred
}
