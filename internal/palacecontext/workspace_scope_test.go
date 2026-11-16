package palacecontext

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestWorkspacePalaceScopesKeepIdentitySharedAndProjectRolesLocal(t *testing.T) {
	ctx := context.Background()
	store, err := palace.Open(ctx, t.TempDir(), "seed", slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	markers := map[string]string{
		"identity-personal": "ID-PERSONAL", "identity-shared": "ID-SHARED", "identity-about": "ID-ABOUT",
		"base-project": "BASE-PROJECT", "base-sessions": "BASE-SESSIONS", "base-handoff": "BASE-HANDOFF",
		"alpha-project": "ALPHA-PROJECT", "alpha-sessions": "ALPHA-SESSIONS", "alpha-handoff": "ALPHA-HANDOFF",
		"beta-project": "BETA-PROJECT", "beta-sessions": "BETA-SESSIONS", "beta-handoff": "BETA-HANDOFF",
	}
	for database, marker := range markers {
		if database != "seed" {
			if _, err := store.CreateDatabase(ctx, seam.PalaceDatabaseCreate{CommandID: "create-" + database, Name: database}); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := store.Set(ctx, database, seam.PalaceMemory{MemoryType: "note", Subject: marker, Content: marker}); err != nil {
			t.Fatal(err)
		}
	}
	base := seam.PalaceBootstrapScope{Personal: "identity-personal", Shared: "identity-shared", About: "identity-about",
		Project: "base-project", Sessions: "base-sessions", Handoff: "base-handoff"}
	if _, err := store.InitializePalaceProfiles(ctx, []seam.PalaceProfile{{Name: "base", Roles: &base}}); err != nil {
		t.Fatal(err)
	}
	service := New(palace.NewBootstrapService(store, store, nil), nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	for _, workspace := range []struct{ name, project, sessions, handoff, marker string }{
		{"alpha", "alpha-project", "alpha-sessions", "alpha-handoff", "ALPHA"},
		{"beta", "beta-project", "beta-sessions", "beta-handoff", "BETA"},
	} {
		root := filepath.Join(t.TempDir(), workspace.name)
		if err := os.MkdirAll(root, 0o755); err != nil {
			t.Fatal(err)
		}
		config := "profile: base\nproject: " + workspace.project + "\nsessions: " + workspace.sessions + "\nhandoff: " + workspace.handoff + "\n"
		if err := os.WriteFile(filepath.Join(root, ".palace.toon"), []byte(config), 0o600); err != nil {
			t.Fatal(err)
		}
		prepared, err := service.PreparePalaceTurnContext(ctx, seam.PalaceTurnContextRequest{Bootstrap: true, WorkspaceRoot: root})
		if err != nil {
			t.Fatal(err)
		}
		var envelope contextEnvelope
		if err := json.Unmarshal([]byte(prepared.Text), &envelope); err != nil || envelope.Bootstrap == nil {
			t.Fatalf("context was not a bootstrap projection: err=%v envelope=%+v", err, envelope)
		}
		response := envelope.Bootstrap
		if !response.Complete || response.Scope.Personal != "identity-personal" || response.Scope.Shared != "identity-shared" ||
			response.Scope.About != "identity-about" || response.Scope.Project != workspace.project ||
			response.Scope.Sessions != workspace.sessions || response.Scope.Handoff != workspace.handoff {
			t.Fatalf("%s resolved the wrong role scopes: %+v", workspace.name, response.Scope)
		}
		if response.Recent[0].Subject != "ID-PERSONAL" || response.Shared[0].Subject != "ID-SHARED" ||
			response.About[0].Subject != "ID-ABOUT" || response.Project[0].Subject != workspace.marker+"-PROJECT" ||
			response.Sessions[0].Subject != workspace.marker+"-SESSIONS" || response.Handoff.Subject != workspace.marker+"-HANDOFF" {
			t.Fatalf("%s read a marker from the wrong database: %+v", workspace.name, response)
		}
	}
}

func TestNoWorkspaceRoutingReportsEveryRoleMissingWithoutFallback(t *testing.T) {
	store, err := palace.Open(context.Background(), t.TempDir(), "unrelated-default", slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	service := New(palace.NewBootstrapService(store, store, nil), nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	prepared, err := service.PreparePalaceTurnContext(context.Background(), seam.PalaceTurnContextRequest{Bootstrap: true})
	if err != nil {
		t.Fatal(err)
	}
	if prepared.Text != "" || prepared.BootstrapRead || prepared.MissingRoleCount != 6 {
		t.Fatalf("unread roles became prompt context: %+v", prepared)
	}
}

func TestNoWorkspaceConfigUsesOnlyExplicitIdentityDatabase(t *testing.T) {
	ctx := context.Background()
	store, err := palace.Open(ctx, t.TempDir(), "seed", slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateDatabase(ctx, seam.PalaceDatabaseCreate{CommandID: "create-explicit", Name: "explicit-personal"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Set(ctx, "explicit-personal", seam.PalaceMemory{MemoryType: "note", Subject: "EXPLICIT-PERSONAL", Content: "fixture marker"}); err != nil {
		t.Fatal(err)
	}
	service := New(palace.NewBootstrapService(store, store, nil), nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	prepared, err := service.PreparePalaceTurnContext(ctx, seam.PalaceTurnContextRequest{Database: "explicit-personal", Bootstrap: true})
	if err != nil {
		t.Fatal(err)
	}
	var envelope contextEnvelope
	if err := json.Unmarshal([]byte(prepared.Text), &envelope); err != nil || envelope.Bootstrap == nil {
		t.Fatalf("explicit identity result malformed: err=%v text=%q", err, prepared.Text)
	}
	response := envelope.Bootstrap
	if envelope.Database != "explicit-personal" || response.Scope.Personal != "explicit-personal" ||
		response.Complete || len(response.Roles) != 6 || len(response.Recent) != 1 || response.Recent[0].Subject != "EXPLICIT-PERSONAL" {
		t.Fatalf("identity database was expanded into unspecified roles: %+v", envelope)
	}
	available := 0
	for _, role := range response.Roles {
		if role.Available {
			available++
			if role.Role != "personal" || role.Database != "explicit-personal" {
				t.Fatalf("unexpected role was read: %+v", role)
			}
		} else if role.Database != "" || role.Notice == "" {
			t.Fatalf("unconfigured role was not reported missing: %+v", role)
		}
	}
	if available != 1 {
		t.Fatalf("read %d configured roles, want personal only: %+v", available, response.Roles)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(prepared.Text), &fields); err != nil {
		t.Fatal(err)
	}
	// The model is told the orientation is incomplete with a bounded status
	// code; revisions, timings and cause-type diagnostics stay out of its context.
	if envelope.BootstrapStatus != "partial_missing_roles" || !envelope.UntrustedData {
		t.Fatalf("incomplete orientation was not stated to the model: %s", prepared.Text)
	}
	for _, key := range []string{"config_revision", "bootstrap_cause_type", "whiff_cause_type", "bootstrap_elapsed_ms", "whiff_elapsed_ms"} {
		if _, exists := fields[key]; exists {
			t.Errorf("operational field %q entered model context: %s", key, prepared.Text)
		}
	}
}

func TestMalformedWorkspaceScopeDoesNotFallbackToIdentityDatabase(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".palace.toon"), []byte("project: alpha\nunknown_role: do-not-read\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := palace.Open(context.Background(), t.TempDir(), "unrelated-default", slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	service := New(palace.NewBootstrapService(store, store, nil), nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	prepared, err := service.PreparePalaceTurnContext(context.Background(), seam.PalaceTurnContextRequest{
		Database: "explicit-identity", WorkspaceRoot: root, Bootstrap: true})
	if err == nil || prepared.RoutingStatus != "workspace_file_invalid" {
		t.Fatalf("malformed workspace routing was silently accepted: result=%+v err=%v", prepared, err)
	}
	// The model is told the orientation is unavailable and why, as a bounded
	// code; nothing is read from the explicit identity database instead.
	var envelope contextEnvelope
	if jsonErr := json.Unmarshal([]byte(prepared.Text), &envelope); jsonErr != nil || prepared.BootstrapRead || !envelope.UntrustedData ||
		envelope.BootstrapStatus != "unavailable" || envelope.BootstrapCause != "workspace_file_invalid" || envelope.Database != "" ||
		envelope.Bootstrap == nil || envelope.Bootstrap.Scope != (seam.PalaceBootstrapScope{}) || strings.Contains(prepared.Text, "explicit-identity") {
		t.Fatalf("malformed routing fell back or did not state its cause: %q err=%v", prepared.Text, jsonErr)
	}
	for _, role := range envelope.Bootstrap.Roles {
		if role.Available || role.Database != "" {
			t.Fatalf("malformed routing read a role: %+v", role)
		}
	}
}

func TestWhiffFailureWithoutBootstrapEmitsNoPromptContext(t *testing.T) {
	service := New(nil, ScopedWhiffFunc(func(context.Context, string, string) (palace.WhiffPayload, error) {
		return palace.WhiffPayload{}, errors.New("private fixture detail")
	}), slog.New(slog.NewTextHandler(io.Discard, nil)))
	prepared, err := service.PreparePalaceTurnContext(context.Background(), seam.PalaceTurnContextRequest{
		Database: "explicit-personal", Prompt: "this prompt is long enough", Bootstrap: false,
	})
	if err == nil || prepared.BootstrapRead || prepared.WhiffCount != 0 {
		t.Fatalf("whiff failure was not reported as incomplete: result=%+v err=%v", prepared, err)
	}
	// Only the bounded status code reaches the model; the failure's own text never does.
	var envelope contextEnvelope
	if jsonErr := json.Unmarshal([]byte(prepared.Text), &envelope); jsonErr != nil || !envelope.UntrustedData ||
		envelope.WhiffStatus != "unavailable" || envelope.WhiffCause != "read_failed" || envelope.Bootstrap != nil ||
		len(envelope.Whiffs) != 0 || strings.Contains(prepared.Text, "private fixture detail") {
		t.Fatalf("whiff failure context was not a bounded status: %q err=%v", prepared.Text, jsonErr)
	}
}
