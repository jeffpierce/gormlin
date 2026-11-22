package palacecontext

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"testing"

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
	logs.Reset()
	prepared, err = service.PreparePalaceTurnContext(ctx, seam.PalaceTurnContextRequest{Bootstrap: true, StandingAgentID: "agent:nobody:main", Database: "prime"})
	if err != nil {
		t.Fatalf("unknown profile failed the turn: %v", err)
	}
	if !strings.Contains(logs.String(), "level=WARN") || !strings.Contains(logs.String(), "profile=nobody") || !strings.Contains(logs.String(), "source=fallback") {
		t.Fatalf("unknown profile did not WARN with name: %s", logs.String())
	}
	if prepared.MissingRoleCount != 5 {
		t.Fatalf("fallback should read only the personal role, missing=%d", prepared.MissingRoleCount)
	}
}
