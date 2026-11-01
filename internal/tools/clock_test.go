package tools

import (
	"context"
	"testing"
	"time"
)

func TestClockHandlerFormat(t *testing.T) {
	got, err := ClockHandler(context.Background(), ToolCall{})
	if err != nil {
		t.Fatalf("ClockHandler returned err %v", err)
	}
	parsed, err := time.Parse(time.RFC1123, got)
	if err != nil {
		t.Fatalf("ClockHandler output %q does not parse as RFC1123: %v", got, err)
	}
	if d := time.Since(parsed); d < 0 || d > time.Minute {
		t.Fatalf("ClockHandler output %q is not close to now (delta %v)", got, d)
	}
}

func TestClockDefinitionNoArguments(t *testing.T) {
	def := ClockDefinition()
	if def.Name != ClockToolName {
		t.Fatalf("Name = %q, want %q", def.Name, ClockToolName)
	}
	if len(def.InputSchema) == 0 {
		t.Fatalf("InputSchema is empty")
	}
}

func TestRegisterClock(t *testing.T) {
	r := NewRegistry()
	RegisterClock(r)

	defs := r.Definitions()
	if len(defs) != 1 || defs[0].Name != ClockToolName {
		t.Fatalf("Definitions() = %+v, want exactly the clock tool", defs)
	}

	got, err := r.Run(fullTierContext(context.Background()), ToolCall{ID: "1", Name: ClockToolName})
	if err != nil || got.IsError {
		t.Fatalf("Run(clock) = %+v, err %v, want a successful result", got, err)
	}
}
