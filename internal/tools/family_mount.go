package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sort"
	"strings"
)

type familyState struct {
	spec    FamilySpec
	actions map[string]*mountedAction
	order   []string
}

// MountFamily adds one member to the provider-visible family spec.Name and
// re-registers that single definition with the merged schema. A second mount
// of the same family action replaces the first. Members arrive from separate
// wiring sites with their own dependencies, so the family is built up
// incrementally; the registry only ever holds the one family definition.
func (r *Registry) MountFamily(spec FamilySpec, m Member) error {
	expanded, _, err := m.expand(spec.Name)
	if err != nil {
		return err
	}
	r.mu.Lock()
	if r.families == nil {
		r.families = map[string]*familyState{}
	}
	f := r.families[spec.Name]
	if f == nil {
		f = &familyState{spec: spec, actions: map[string]*mountedAction{}}
		r.families[spec.Name] = f
	}
	if spec.Intro != "" {
		f.spec.Intro = spec.Intro
	}
	for _, a := range expanded {
		if _, dup := f.actions[a.action]; !dup {
			f.order = append(f.order, a.action)
		}
		f.actions[a.action] = a
	}
	list := make([]*mountedAction, 0, len(f.order))
	for _, name := range f.order {
		list = append(list, f.actions[name])
	}
	snapshot := &familyState{spec: f.spec, actions: map[string]*mountedAction{}}
	for _, a := range list {
		snapshot.actions[a.action] = a
	}
	r.mu.Unlock()

	schema, err := buildFamilySchema(f.spec, list)
	if err != nil {
		return err
	}
	def := ToolDefinition{Name: spec.Name, Description: familyDescription(f.spec, list), InputSchema: schema}
	waits := map[string]bool{}
	for _, a := range list {
		if a.wait {
			waits[a.action] = true
		}
	}
	r.register(def, registeredHandler{rich: snapshot.dispatch, waitActions: waits})
	return nil
}

// MustMountFamily is MountFamily for startup wiring, where a member that does
// not fit its family is a programming error that must not boot silently.
func (r *Registry) MustMountFamily(spec FamilySpec, m Member) {
	if err := r.MountFamily(spec, m); err != nil {
		panic(fmt.Sprintf("tools: mount %s: %v", spec.Name, err))
	}
}

func (f *familyState) actionNames() []string {
	out := make([]string, 0, len(f.actions))
	for name := range f.actions {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// dispatch validates the family envelope and hands the call to the member
// that owns its action. Errors carry family.action so the model can correct
// the exact call.
func (f *familyState) dispatch(ctx context.Context, call ToolCall) (ToolResult, error) {
	family := f.spec.Name
	var args map[string]json.RawMessage
	if len(strings.TrimSpace(string(call.Arguments))) > 0 {
		if err := json.Unmarshal(call.Arguments, &args); err != nil {
			return ToolResult{}, fmt.Errorf("%s: arguments must be a JSON object: %w", family, err)
		}
	}
	if args == nil {
		args = map[string]json.RawMessage{}
	}
	action := f.spec.Action
	if !f.spec.Atomic {
		if err := json.Unmarshal(args["action"], &action); err != nil || action == "" {
			return ToolResult{}, fmt.Errorf("%s: action is required and must be one of %s", family, joinQuoted(f.actionNames()))
		}
	}
	a := f.actions[action]
	if a == nil {
		return ToolResult{}, fmt.Errorf("%s: action %q is not available; use one of %s", family, action, joinQuoted(f.actionNames()))
	}
	for field := range args {
		if field == "action" && !f.spec.Atomic || a.fields[field] {
			continue
		}
		slog.Info("tool family field refused", "module", "tools", "decision_point", "family_fields",
			"family", family, "action", action, "field", field, "tool_call_id", call.ID)
		return ToolResult{}, fmt.Errorf("%s.%s: field %q is not accepted for this action (it takes %s)", family, action, field, joinQuoted(sortedKeys(a.fields)))
	}
	if a.native != "" {
		args["action"], _ = json.Marshal(a.native)
	} else {
		delete(args, "action")
	}
	body, err := json.Marshal(args)
	if err != nil {
		return ToolResult{}, fmt.Errorf("%s.%s: %w", family, action, err)
	}
	inner := call
	inner.Name, inner.Arguments = a.member.Def.Name, body
	slog.Debug("tool family dispatch", "module", "tools", "decision_point", "family_dispatch",
		"family", family, "action", action, "member", a.member.Def.Name, "native_action", a.native, "tool_call_id", call.ID)
	result, err := a.member.Handler(ctx, inner)
	if err != nil {
		return result, fmt.Errorf("%s.%s: %w", family, action, err)
	}
	return result, nil
}

// WaitSubject names a call for the operator-wait class: family.action when the
// call carries an action, else the tool name.
func WaitSubject(call ToolCall) string {
	var head struct {
		Action string `json:"action"`
	}
	_ = json.Unmarshal(call.Arguments, &head)
	if head.Action == "" {
		return call.Name
	}
	return call.Name + "." + head.Action
}
