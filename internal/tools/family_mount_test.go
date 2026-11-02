package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// A regression for the shared wire contract of a folded family: one flat
// definition, the member's native action restored for its handler, precise
// family.action errors, the operator-wait class on one action only, and a
// role grant that names one action refusing its sibling.
func familyFixture(t *testing.T) (*Registry, *[]string) {
	t.Helper()
	var seen []string
	echo := func(_ context.Context, call ToolCall) (ToolResult, error) {
		seen = append(seen, call.Name+" "+string(call.Arguments))
		return TextResult("ok"), nil
	}
	r := NewRegistry(allowAll{})
	r.MustMountFamily(DAGFamily, Member{Def: ToolDefinition{Name: "dag", Description: "dag text", InputSchema: json.RawMessage(
		`{"type":"object","properties":{"action":{"type":"string","enum":["status"]},"run_id":{"type":"string"}},"required":["action"],"additionalProperties":false}`)}, Handler: echo})
	r.MustMountFamily(DAGFamily, Member{Implicit: "task_hold", Wait: []string{"task_hold"}, Def: ToolDefinition{Name: "dag_hold", Description: "hold text", InputSchema: json.RawMessage(
		`{"type":"object","properties":{"question":{"type":"string"}},"required":["question"],"additionalProperties":false}`)}, Handler: echo})
	return r, &seen
}

func TestFamilyIsOneFlatDefinitionAndRestoresNativeAction(t *testing.T) {
	r, seen := familyFixture(t)
	defs := r.Definitions()
	if len(defs) != 1 || defs[0].Name != "dag" {
		t.Fatalf("definitions = %+v, want the one dag family", defs)
	}
	var root map[string]json.RawMessage
	_ = json.Unmarshal(defs[0].InputSchema, &root)
	for _, bad := range []string{"oneOf", "anyOf", "allOf"} {
		if _, ok := root[bad]; ok {
			t.Fatalf("top-level %s in %s", bad, defs[0].InputSchema)
		}
	}
	if !strings.Contains(string(defs[0].InputSchema), `"enum":["status","task_hold"]`) {
		t.Fatalf("action enum missing task_hold: %s", defs[0].InputSchema)
	}
	waits := map[string]bool{}
	ctx := WithExecutionContext(context.Background(), ExecutionContext{PermissionTier: testFullTier,
		EnterTool: func(_ context.Context, id string, wait bool) (func(context.Context) error, error) {
			waits[id] = wait
			return nil, nil
		}})
	if res, _ := r.Run(ctx, ToolCall{ID: "1", Name: "dag", Arguments: json.RawMessage(`{"action":"task_hold","question":"which?"}`)}); res.IsError {
		t.Fatalf("task_hold refused: %+v", res)
	}
	if res, _ := r.Run(ctx, ToolCall{ID: "2", Name: "dag", Arguments: json.RawMessage(`{"action":"status","run_id":"r"}`)}); res.IsError {
		t.Fatalf("status refused: %+v", res)
	}
	if !waits["1"] || waits["2"] {
		t.Fatalf("operator-wait entry = %v, want only the hold call to wait", waits)
	}
	if len(*seen) != 2 || (*seen)[0] != `dag_hold {"question":"which?"}` || (*seen)[1] != `dag {"action":"status","run_id":"r"}` {
		t.Fatalf("member handlers saw %q", *seen)
	}
}

func TestFamilyErrorsNameFamilyAndAction(t *testing.T) {
	r, _ := familyFixture(t)
	ctx := fullTierContext(context.Background())
	res, _ := r.Run(ctx, ToolCall{ID: "1", Name: "dag", Arguments: json.RawMessage(`{"action":"status","question":"x"}`)})
	if !res.IsError || !strings.Contains(res.Content, `dag.status: field "question" is not accepted`) {
		t.Fatalf("stray field: %+v", res)
	}
	res, _ = r.Run(ctx, ToolCall{ID: "2", Name: "dag", Arguments: json.RawMessage(`{"action":"hold"}`)})
	if !res.IsError || !strings.Contains(res.Content, `dag: action "hold" is not available`) {
		t.Fatalf("unknown action: %+v", res)
	}
}

func TestFamilyWaitsOnTheOperatorOnlyForTheHoldAction(t *testing.T) {
	r, _ := familyFixture(t)
	if !r.IsOperatorWait("dag.task_hold") || r.IsOperatorWait("dag.status") || r.IsOperatorWait("dag") {
		t.Fatal("operator-wait class must belong to dag.task_hold alone")
	}
	call := ToolCall{Name: "dag", Arguments: json.RawMessage(`{"action":"task_hold","question":"q"}`)}
	if WaitSubject(call) != "dag.task_hold" {
		t.Fatalf("WaitSubject = %q", WaitSubject(call))
	}
}

func TestActionScopedGrantRefusesSiblingAction(t *testing.T) {
	r, _ := familyFixture(t)
	set, err := ResolveAdmitted("worker (role entry #4)", []string{"dag.task_hold"}, r.Definitions())
	if err != nil {
		t.Fatal(err)
	}
	narrowed, _ := set.FilterDefinitions(r.Definitions())
	if !strings.Contains(string(narrowed[0].InputSchema), `"enum":["task_hold"]`) {
		t.Fatalf("schema not narrowed: %s", narrowed[0].InputSchema)
	}
	ctx := WithExecutionContext(context.Background(), ExecutionContext{Admitted: set, PermissionTier: testFullTier})
	res, _ := r.Run(ctx, ToolCall{ID: "1", Name: "dag", Arguments: json.RawMessage(`{"action":"status"}`)})
	if !res.IsError || !strings.Contains(res.Content, CodeToolRoleDenied) || !strings.Contains(res.Content, "dag.status") {
		t.Fatalf("sibling action not refused: %+v", res)
	}
}
