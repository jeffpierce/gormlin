package palacecontext

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestAgentProfileRoutesSixRolesAndUnknownProfileFallsBack(t *testing.T) {
	ctx := context.Background()
	store, err := palace.Open(ctx, t.TempDir(), "seed", slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	for _, database := range []string{"prime", "gormlin", "jeff", "prime_sessions", "prime_handoff"} {
		if _, err := store.CreateDatabase(ctx, seam.PalaceDatabaseCreate{CommandID: "create-" + database, Name: database}); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Set(ctx, database, seam.PalaceMemory{MemoryType: "note", Subject: "M-" + database, Content: "marker"}); err != nil {
			t.Fatal(err)
		}
	}
	roles := seam.PalaceBootstrapScope{Personal: "prime", Shared: "gormlin", About: "jeff", Project: "gormlin", Sessions: "prime_sessions", Handoff: "prime_handoff"}
	if _, err := store.InitializePalaceProfiles(ctx, []seam.PalaceProfile{{Name: "prime", Roles: &roles}}); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	service := New(palace.NewBootstrapService(store, store, nil), nil, slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))

	prepared, err := service.PreparePalaceTurnContext(ctx, seam.PalaceTurnContextRequest{Bootstrap: true, StandingAgentID: "agent:prime:main", Database: "prime"})
	if err != nil {
		t.Fatal(err)
	}
	var envelope contextEnvelope
	if err := json.Unmarshal([]byte(prepared.Text), &envelope); err != nil || envelope.Bootstrap == nil {
		t.Fatalf("not a bootstrap projection: err=%v text=%s", err, prepared.Text)
	}
	if envelope.Bootstrap.Scope != roles || envelope.Bootstrap.Handoff.Subject != "M-prime_handoff" || envelope.Bootstrap.Sessions[0].Subject != "M-prime_sessions" {
		t.Fatalf("agent profile did not route the six roles: %+v", envelope.Bootstrap)
	}
	if !strings.Contains(logs.String(), "source=agent_profile") || !strings.Contains(logs.String(), "profile=prime") {
		t.Fatalf("route source not logged: %s", logs.String())
	}

	// An agent whose profile does not exist degrades to the single database.
	// That is a normal setup, not a fault: INFO once per agent and profile per
	// process, never a WARN per worker (gormlin_bugs:201). The agent id is
	// unique per run because the once-per-process memory is package state.
	nobody := seam.OpaqueID(fmt.Sprintf("agent:nobody:%d", time.Now().UnixNano()))
	logs.Reset()
	prepared, err = service.PreparePalaceTurnContext(ctx, seam.PalaceTurnContextRequest{Bootstrap: true, StandingAgentID: nobody, Database: "prime"})
	if err != nil {
		t.Fatalf("unknown profile failed the turn: %v", err)
	}
	first := logs.String()
	if strings.Contains(first, "level=WARN") || !strings.Contains(first, "level=INFO") || !strings.Contains(first, "agent has no configured profile") ||
		!strings.Contains(first, "profile=nobody") || !strings.Contains(first, "source=fallback") {
		t.Fatalf("unknown profile should log INFO once with its name, not WARN: %s", first)
	}
	logs.Reset()
	if _, err := service.PreparePalaceTurnContext(ctx, seam.PalaceTurnContextRequest{Bootstrap: true, StandingAgentID: nobody, Database: "prime"}); err != nil {
		t.Fatalf("unknown profile failed the second turn: %v", err)
	}
	if again := logs.String(); strings.Contains(again, "level=WARN") || strings.Contains(again, "level=INFO msg=\"palace automatic context: agent has no configured profile\"") {
		t.Fatalf("unknown profile repeated above DEBUG: %s", again)
	}
	if prepared.MissingRoleCount != 5 {
		t.Fatalf("fallback should read only the personal role, missing=%d", prepared.MissingRoleCount)
	}
}
