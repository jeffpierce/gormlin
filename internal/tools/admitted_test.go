package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

const fsSchema = `{"type":"object","properties":{"action":{"type":"string","enum":["read","write","delete"]},"path":{"type":"string"}},"required":["action"]}`

func admittedFixture() []ToolDefinition {
	return []ToolDefinition{
		{Name: "fs", Description: "files", InputSchema: json.RawMessage(fsSchema)},
		{Name: "web_search", Description: "search", InputSchema: json.RawMessage(`{"type":"object"}`)},
	}
}

func TestAdmittedSetNarrowsDefinitionsAndRefusesOutsideCalls(t *testing.T) {
	defs := admittedFixture()
	set, err := ResolveAdmitted("worker (role entry #3)", []string{"fs.read"}, defs)
	if err != nil {
		t.Fatal(err)
	}
	filtered, err := set.FilterDefinitions(defs)
	if err != nil || len(filtered) != 1 || filtered[0].Name != "fs" {
		t.Fatalf("filtered = %+v, %v; want only fs", filtered, err)
	}
	if !strings.Contains(string(filtered[0].InputSchema), `"enum":["read"]`) {
		t.Fatalf("action enum was not narrowed: %s", filtered[0].InputSchema)
	}

	registry := NewRegistry(allowAll{})
	for _, def := range defs {
		registry.Register(def, func(context.Context, ToolCall) (string, error) { return "ran", nil })
	}
	ctx := WithExecutionContext(context.Background(), ExecutionContext{Admitted: set})
	denied, _ := registry.Run(ctx, ToolCall{ID: "1", Name: "fs", Arguments: json.RawMessage(`{"action":"write","path":"x"}`)})
	if !denied.IsError || !strings.Contains(denied.Content, CodeToolRoleDenied) || !strings.Contains(denied.Content, "worker (role entry #3)") || !strings.Contains(denied.Content, "fs.write") {
		t.Fatalf("sibling action was not refused with role and subject: %+v", denied)
	}
	allowed, _ := registry.Run(ctx, ToolCall{ID: "2", Name: "fs", Arguments: json.RawMessage(`{"action":"read","path":"x"}`)})
	if allowed.IsError {
		t.Fatalf("granted action was refused: %+v", allowed)
	}
	if res, _ := registry.Run(ctx, ToolCall{ID: "3", Name: "web_search", Arguments: json.RawMessage(`{}`)}); !res.IsError {
		t.Fatal("a tool outside the list ran")
	}
}

func TestAdmittedSetRefusesUnknownSubjects(t *testing.T) {
	defs := admittedFixture()
	for _, subject := range []string{"nope", "fs.nuke", ""} {
		if _, err := ResolveAdmitted("r", []string{subject}, defs); err == nil {
			t.Errorf("subject %q resolved", subject)
		}
	}
	if all, err := ResolveAdmitted("r", []string{"*"}, defs); err != nil || !all.Allows("fs", "delete") {
		t.Fatalf("wildcard did not admit everything: %v", err)
	}
}

type allowAll struct{}

func (allowAll) Decide(context.Context, Origin, string, string, Resource) Decision {
	return Decision{Allow: true}
}
