// Package tools is the host-side tool round-trip: a Registry of definitions
// and handlers the provider adapter advertises and the dispatch path (see
// internal/message/toolloop.go) executes on the provider's behalf.
package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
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
}

// Registry is the host-side tool catalog: definitions for the provider
// request and handlers for the dispatch round-trip.
//
// Ownership: mu guards defs and byName, the registry's only mutable state.
// Register is expected to run during startup wiring before any Run call, but
// the lock makes concurrent Register/Run/Definitions calls safe regardless.
type Registry struct {
	mu     sync.RWMutex
	defs   []ToolDefinition
	byName map[string]registeredHandler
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

// Run executes call.Name against its registered handler and always returns a
// ToolResult, never a dropped call: an unregistered name and a handler error
// both become ToolResult{IsError:true} carrying a text block. The returned
// error is reserved for a host-side fault Run itself cannot turn into a
// result (there is currently no such path); callers should still check it.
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
			err = fmt.Errorf("tool completion fence panicked")
		}
	}()
	return done(ctx)
}

func (r *Registry) Run(ctx context.Context, call ToolCall) (result ToolResult, err error) {
	r.mu.RLock()
	h, ok := r.byName[call.Name]
	r.mu.RUnlock()

	if !ok {
		return errorToolResult(call.ID, fmt.Sprintf("tool %q is not registered", call.Name)), nil
	}
	execution := ExecutionContextFrom(ctx)
	execution.ToolCallID = call.ID
	ctx = WithExecutionContext(ctx, execution)
	family, action, args := admissionPair(call)
	var workspaceRoots []string
	if execution.WorkspaceRoot != "" {
		workspaceRoots = []string{execution.WorkspaceRoot}
	}
	if !execution.Admitted.Allows(family, action) {
		slog.Info("tool call refused by role", "receipt", true, "module", "tools", "decision_point", "role_admission",
			"role", execution.Admitted.Role, "subject", family+"."+action, "operation_id", execution.OperationID,
			"tool_call_id", call.ID, "cause", "outside_admitted_set")
		return errorToolResult(call.ID, execution.Admitted.Denial(family, action)), nil
	}
	if ctx, err = r.capturePalaceDatabase(ctx, family, args); err != nil {
		return errorToolResultFromError(call.ID, err), nil
	}
	resource := admissionResource(family, action, args, workspaceRoots)
	origin := OriginFromContext(ctx)
	origin.PermissionTier = execution.PermissionTier
	origin.OperationID, origin.ToolCallID = string(execution.OperationID), call.ID
	origin.ConversationID = string(execution.ConversationTarget.ConversationID)
	if origin.ConversationID == "" && execution.AcceptedOrigin != nil {
		origin.ConversationID = string(execution.AcceptedOrigin.ConversationID)
	}
	origin.WorkspaceRoots = workspaceRoots
	if tier, ok := args["permission_tier"].(string); ok {
		origin.ChildTier = seam.PermissionTier(tier)
	}
	if !tierAdmissionMatches(ctx, call.ID, family, action) {
		decision := r.policy.Decide(ctx, origin, family, action, resource)
		if !decision.Allow {
			resolved := origin.PermissionTier
			if !resolved.Tier.Valid() {
				return errorToolResult(call.ID, CodeToolTierDenied+": "+decision.Reason), nil
			}
			class := ActionClass(family, action)
			return errorToolResult(call.ID, CodeToolTierDenied+": "+tierRefusalSentence(origin, resolved, family, action, class, decision.Reason)), nil
		}
		if refused := r.admitUnresolvedPermission(ctx, call, execution, origin, family, action, args, resource); refused != nil {
			return *refused, nil
		}
		ctx = withTierAdmission(ctx, call.ID, family, action)
	}
	operatorWait := h.operatorWait || h.waitActions[action]
	if execution.EnterTool == nil && operatorWait {
		return errorToolResult(call.ID, "operator-wait tool authority is unavailable"), nil
	}
	var complete func(context.Context) error
	if execution.EnterTool != nil {
		complete, err = execution.EnterTool(ctx, call.ID, operatorWait)
		if err != nil {
			return errorToolResultFromError(call.ID, err), nil
		}
	}
	return runWithStopResult(ctx, call, func(runCtx context.Context) (ToolResult, error) {
		return r.invokePermissionHandler(runCtx, h, call, complete, execution, origin, family, args)
	})
}

// invokeHandler runs one admitted handler. Its recover and completion fence
// stay with the handler, which may outlive Run after an operator Stop.
func invokeHandler(ctx context.Context, h registeredHandler, call ToolCall, complete func(context.Context) error) (result ToolResult, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			logHandlerPanic(call, recovered)
			result = interruptedToolResult(ctx, call.ID, ToolResult{}, fmt.Errorf("tool handler panicked"))
			err = nil
		}
		if completionErr := safeToolCompletion(complete, ctx); completionErr != nil {
			result = interruptedToolResult(ctx, call.ID, result, completionErr)
			err = nil
		}
	}()

	if h.rich != nil {
		result, err = h.rich(ctx, call)
		if err != nil {
			return errorToolResultFromError(call.ID, err), nil
		}
		result.ToolCallID = call.ID
		if len(result.Blocks) == 0 {
			result.Blocks = []Block{{Type: BlockTypeText, Text: result.Content}}
		}
		return result, nil
	}
	if h.legacy == nil {
		return errorToolResult(call.ID, fmt.Sprintf("tool %q has no handler", call.Name)), nil
	}
	content, handlerErr := h.legacy(ctx, call)
	if handlerErr != nil {
		return errorToolResultFromError(call.ID, handlerErr), nil
	}
	result = TextResult(content)
	result.ToolCallID = call.ID
	return result, nil
}

type tierAdmissionKey struct{}

type tierAdmission struct{ callID, family, action string }

func withTierAdmission(ctx context.Context, callID, family, action string) context.Context {
	return context.WithValue(ctx, tierAdmissionKey{}, tierAdmission{callID, family, action})
}

func tierAdmissionMatches(ctx context.Context, callID, family, action string) bool {
	value, _ := ctx.Value(tierAdmissionKey{}).(tierAdmission)
	return value.callID == callID && value.family == family && value.action == action
}
func errorToolResult(toolCallID, message string) ToolResult {
	result := TextResult(message)
	result.ToolCallID = toolCallID
	result.IsError = true
	return result
}
