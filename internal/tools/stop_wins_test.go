package tools

import (
	"context"
	"strings"
	"testing"
	"time"
)

// The project lead, 2026-10-27: "there should be no point that I am unable to assert
// control over my own application". A handler that never looks at its
// context must still give control back as soon as Stop lands.
func TestStopReturnsWhileHandlerIgnoresContext(t *testing.T) {
	registry := NewRegistry()
	release := make(chan struct{})
	started := make(chan struct{})
	finished := make(chan struct{})
	registry.RegisterRich(ToolDefinition{Name: "stubborn"}, func(context.Context, ToolCall) (ToolResult, error) {
		close(started)
		<-release // ignores ctx entirely, like the 2.5M-path stat loop did
		close(finished)
		return TextResult("late success"), nil
	})
	ctx, cancel := context.WithCancel(fullTierContext(context.Background()))
	type ran struct {
		result ToolResult
		err    error
	}
	done := make(chan ran, 1)
	go func() {
		result, err := registry.Run(ctx, ToolCall{ID: "call-1", Name: "stubborn"})
		done <- ran{result, err}
	}()
	<-started
	cancel()
	select {
	case got := <-done:
		if got.err != nil || !got.result.IsError || !strings.Contains(got.result.Content, "context canceled") || got.result.Canonical == nil {
			t.Fatalf("stop did not produce the cancelled tool result: %+v err=%v", got.result, got.err)
		}
		if strings.Contains(got.result.Content, "late success") {
			t.Fatalf("a result that finished after Stop was reported: %+v", got.result)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run kept waiting on a handler after Stop")
	}
	close(release)
	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("released handler never finished")
	}
}

// A result already in hand when Stop lands is not thrown away.
func TestFinishedResultStillWinsOverStop(t *testing.T) {
	registry := NewRegistry()
	registry.RegisterRich(ToolDefinition{Name: "quick"}, func(context.Context, ToolCall) (ToolResult, error) {
		return TextResult("done"), nil
	})
	ctx, cancel := context.WithCancel(fullTierContext(context.Background()))
	defer cancel()
	result, err := registry.Run(ctx, ToolCall{ID: "call-2", Name: "quick"})
	if err != nil || result.IsError || result.Content != "done" {
		t.Fatalf("finished result lost: %+v err=%v", result, err)
	}
}
