package main

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestAgentPresenceFailureStreakSurvivesCauseChanges(t *testing.T) {
	var output bytes.Buffer
	runtime := &agentPresenceRuntime{log: slog.New(slog.NewTextHandler(&output, &slog.HandlerOptions{Level: slog.LevelDebug})),
		failures: make(map[seam.OpaqueID]agentPresenceFailure)}
	id := seam.OpaqueID("agent:assistant:main")
	causes := []string{"context deadline exceeded", "connection refused"}
	for i := 0; i < 10; i++ {
		runtime.failure("register", id, errors.New(causes[i%len(causes)]))
	}
	if got := strings.Count(output.String(), "level=WARN"); got != 1 {
		t.Fatalf("WARN count = %d, want one after three consecutive failed reconciles; log: %s", got, output.String())
	}
	if !strings.Contains(output.String(), "failed_reconciles=3") || !strings.Contains(output.String(), "cause=\"context deadline exceeded\"") {
		t.Fatalf("streak warning did not retain count and current cause: %s", output.String())
	}
	if strings.Count(output.String(), "agent.presence.retry_scheduled") != 2 || strings.Count(output.String(), "agent.presence.failed") != 1 {
		t.Fatalf("expected two retry receipts and one threshold warning: %s", output.String())
	}
	if got := runtime.failures[id].count; got != 10 {
		t.Fatalf("failure count = %d, want 10", got)
	}
}
