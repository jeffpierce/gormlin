package tools

import (
	"context"
	"errors"
	"testing"
)

func TestRegistryRunUnregistered(t *testing.T) {
	r := NewRegistry()
	got, err := r.Run(fullTierContext(context.Background()), ToolCall{ID: "1", Name: "nope"})
	if err != nil {
		t.Fatalf("Run returned err %v, want nil (unregistered is a result, not a dropped call)", err)
	}
	if !got.IsError {
		t.Fatalf("Run(%q) = %+v, want IsError true", "nope", got)
	}
	if got.ToolCallID != "1" {
		t.Fatalf("ToolCallID = %q, want %q", got.ToolCallID, "1")
	}
	if len(got.Blocks) != 1 || got.Blocks[0].Type != BlockTypeText || got.Blocks[0].Text != got.Content {
		t.Fatalf("Blocks = %+v, want one text block rendering Content", got.Blocks)
	}
}

func TestRegistryRunSuccess(t *testing.T) {
	r := NewRegistry()
	r.Register(ToolDefinition{Name: "echo"}, func(_ context.Context, call ToolCall) (string, error) {
		return "ok:" + call.Name, nil
	})

	got, err := r.Run(fullTierContext(context.Background()), ToolCall{ID: "2", Name: "echo"})
	if err != nil {
		t.Fatalf("Run returned err %v", err)
	}
	if got.IsError {
		t.Fatalf("Run(echo) = %+v, want IsError false", got)
	}
	if got.Content != "ok:echo" {
		t.Fatalf("Content = %q, want %q", got.Content, "ok:echo")
	}
	if len(got.Blocks) != 1 || got.Blocks[0].Type != BlockTypeText || got.Blocks[0].Text != "ok:echo" || len(got.Blocks[0].Data) != 0 {
		t.Fatalf("Blocks = %+v, want one text rendering block", got.Blocks)
	}
}

func TestRegistryRunRich(t *testing.T) {
	r := NewRegistry()
	r.RegisterRich(ToolDefinition{Name: "rich"}, func(_ context.Context, _ ToolCall) (ToolResult, error) {
		return JSONResult(map[string]string{"status": "ok"})
	})

	got, err := r.Run(fullTierContext(context.Background()), ToolCall{ID: "rich-call", Name: "rich"})
	if err != nil {
		t.Fatalf("Run returned err %v", err)
	}
	if got.ToolCallID != "rich-call" || got.IsError {
		t.Fatalf("Run(rich) = %+v, want call id and no error", got)
	}
	if len(got.Blocks) != 1 || got.Blocks[0].Type != BlockTypeJSON || got.Blocks[0].Text != got.Content {
		t.Fatalf("Blocks = %+v, want the rich JSON block", got.Blocks)
	}
}

func TestRegistryRunHandlerError(t *testing.T) {
	r := NewRegistry()
	wantErr := errors.New("boom")
	r.Register(ToolDefinition{Name: "fails"}, func(_ context.Context, _ ToolCall) (string, error) {
		return "", wantErr
	})

	got, err := r.Run(fullTierContext(context.Background()), ToolCall{ID: "3", Name: "fails"})
	if err != nil {
		t.Fatalf("Run returned err %v, want nil -- a handler failure is a result, never a dropped call", err)
	}
	if !got.IsError || got.Content != wantErr.Error() {
		t.Fatalf("Run(fails) = %+v, want IsError true with content %q", got, wantErr.Error())
	}
	if len(got.Blocks) != 1 || got.Blocks[0].Type != BlockTypeText || got.Blocks[0].Text != wantErr.Error() {
		t.Fatalf("Blocks = %+v, want one error text block", got.Blocks)
	}
}

func TestRegistryRegisterReplacesInPlace(t *testing.T) {
	r := NewRegistry()
	r.Register(ToolDefinition{Name: "b"}, func(context.Context, ToolCall) (string, error) { return "2", nil })
	r.Register(ToolDefinition{Name: "a", Description: "first"}, func(context.Context, ToolCall) (string, error) { return "1", nil })
	r.Register(ToolDefinition{Name: "a", Description: "second"}, func(context.Context, ToolCall) (string, error) { return "3", nil })

	defs := r.Definitions()
	if len(defs) != 2 {
		t.Fatalf("Definitions() len = %d, want 2 (replace must not append a duplicate)", len(defs))
	}
	if defs[0].Name != "a" || defs[0].Description != "second" {
		t.Fatalf("defs[0] = %+v, want sorted name a with the replaced description", defs[0])
	}
	if defs[1].Name != "b" {
		t.Fatalf("defs[1].Name = %q, want %q", defs[1].Name, "b")
	}

	got, _ := r.Run(fullTierContext(context.Background()), ToolCall{Name: "a"})
	if got.Content != "3" {
		t.Fatalf("Run(a) content = %q, want %q (second registration's handler)", got.Content, "3")
	}
}

func TestRegistryDefinitionsIsACopy(t *testing.T) {
	r := NewRegistry()
	r.Register(ToolDefinition{Name: "a"}, func(context.Context, ToolCall) (string, error) { return "", nil })

	defs := r.Definitions()
	defs[0].Name = "mutated"

	defs2 := r.Definitions()
	if defs2[0].Name != "a" {
		t.Fatalf("registry state mutated through a returned Definitions() slice: got %q", defs2[0].Name)
	}
}
