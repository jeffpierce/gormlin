// Package tools is the host-side tool round-trip: a Registry of definitions
// and handlers the provider adapter advertises and the dispatch path (see
// internal/message/toolloop.go) executes on the provider's behalf.
package tools

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ToolCall is one provider-requested tool invocation. Index is the call's
// position within its turn, for a provider that reports tool calls
// out of band from their eventual ordering.
type ToolCall struct {
	ID        string                `json:"id"`
	IDSource  seam.ToolCallIDSource `json:"id_source,omitempty"`
	Name      string                `json:"name"`
	Arguments json.RawMessage       `json:"arguments,omitempty"`
	Index     int                   `json:"index"`
}

// ToolResult is one tool call's outcome. Content remains the text rendering
// used by the existing tool loop; Blocks carries an ordered rich rendering for
// the seam join and operator surface.
type ToolResult struct {
	ToolCallID string  `json:"tool_call_id"`
	Content    string  `json:"content"`
	Blocks     []Block `json:"blocks,omitempty"`
	IsError    bool    `json:"is_error"`
	// EndTurn asks the tool loop to stop after this call and not run the
	// provider again: the operator's next message continues the conversation.
	EndTurn bool `json:"-"`
	// Canonical is an optional already-typed result from a rich gateway. The
	// message join adopts this one canonical shape without flattening media.
	Canonical *seam.ToolResult `json:"-"`
	// Failure says why an error result failed, typed, for the call's unit
	// event (tool_unit.go). It never reaches the model or the wire.
	Failure *Failure `json:"-"`
}

// ToolDefinition is one tool's advertised shape: what a provider adapter
// sends upstream so the provider knows the tool exists and how to call it.
type ToolDefinition struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"input_schema"`
}

// Handler executes one tool call and returns its text rendering, or an error.
type Handler func(ctx context.Context, call ToolCall) (string, error)

// RichHandler executes one tool call and returns its complete rich result, or
// an error. A handler error is normalized by Registry.Run to a text block.
type RichHandler func(ctx context.Context, call ToolCall) (ToolResult, error)

type registeredHandler struct {
	legacy       Handler
	rich         RichHandler
	operatorWait bool
	// waitActions are the family actions that wait on the operator.
	waitActions map[string]bool
	// jobsWorker marks a host-owned tool of a Jobs worker (jobs_worker_tool.go).
	jobsWorker bool
}

// Registry is the host-side tool catalog: definitions for the provider
// request and handlers for the dispatch round-trip.
//
// Ownership: mu guards defs and byName, the registry's only mutable state.
// Register is expected to run during startup wiring before any Run call, but
// the lock makes concurrent Register/Run/Definitions calls safe regardless.
type Registry struct {
	mu   sync.RWMutex
	defs []ToolDefinition
	// workerDefs are the host-owned tools of a Jobs worker. They are in no
	// role's catalog: Definitions leaves them out.
	workerDefs []ToolDefinition
	byName     map[string]registeredHandler
	// families holds the members mounted into each provider-visible family
	// (family_mount.go); guarded by mu.
	families map[string]*familyState
	policy   Policy
	// permission and mcpRisk are the operator's permission authority and the
	// reviewed-MCP lookup (permission.go); nil permission means no operator rules.
	permission    PermissionAuthority
	mcpRisk       MCPRisk
	palaceCatalog PalaceDatabaseCatalog
}

// NewRegistry returns an empty Registry ready for Register calls.
func NewRegistry(policies ...Policy) *Registry {
	var policy Policy = TierPolicy{}
	if len(policies) > 0 && policies[0] != nil {
		policy = policies[0]
	}
	return &Registry{byName: make(map[string]registeredHandler), policy: policy}
}

// Register adds one tool's definition and legacy text handler. A second
// registration for the same name replaces both the definition and handler in
// place; Definitions sorts its returned copy by name.
func (r *Registry) Register(def ToolDefinition, h Handler) {
	r.register(def, registeredHandler{legacy: h})
}

// RegisterRich adds one tool's definition and rich handler. It shares the
// replacement and definition semantics of Register so a name has one active
// handler kind at a time.
func (r *Registry) RegisterRich(def ToolDefinition, h RichHandler) {
	r.register(def, registeredHandler{rich: h})
}

func (r *Registry) RegisterOperatorWait(def ToolDefinition, h RichHandler) {
	r.register(def, registeredHandler{rich: h, operatorWait: true})
}

func (r *Registry) register(def ToolDefinition, h registeredHandler) {
	warnUnclassifiedDefinition(def, nil)
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, exists := r.byName[def.Name]; !exists {
		r.defs = append(r.defs, def)
	} else {
		for i, d := range r.defs {
			if d.Name == def.Name {
				r.defs[i] = def
				break
			}
		}
	}
	r.byName[def.Name] = h
}

// Definitions returns every registered tool definition in name order. The
// returned slice is a copy; mutating it does not affect the registry.
//
// Sorting is load-bearing, not cosmetic: the earlier implementation's registry
// documents the provider prompt-cache prefix requirement.
func (r *Registry) Definitions() []ToolDefinition {
	r.mu.RLock()
	out := make([]ToolDefinition, len(r.defs))
	for i, def := range r.defs {
		out[i] = def
		out[i].InputSchema = append(json.RawMessage(nil), def.InputSchema...)
	}
	r.mu.RUnlock()

	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// IsOperatorWait reports whether subject ("name" or "name.action") waits on
// the operator.
func (r *Registry) IsOperatorWait(subject string) bool {
	name, action, _ := strings.Cut(subject, ".")
	r.mu.RLock()
	h, ok := r.byName[name]
	r.mu.RUnlock()
	return ok && (h.operatorWait || action != "" && h.waitActions[action])
}

func safeToolCompletion(done func(context.Context) error, ctx context.Context) (err error) {
	if done == nil {
		return nil
	}
	defer func() {
		if recover() != nil {
			err = errCompletionFencePanicked
		}
	}()
	return done(ctx)
}

// run is Run's body; Run (tool_unit.go) owns the call's unit event.
