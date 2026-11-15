package toolface

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/tools/palacebootstrap"
)

type parityDenyNetwork struct{}

func (parityDenyNetwork) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("synthetic Palace witness denies network")
}

func parityOffline(t *testing.T) {
	t.Helper()
	old := http.DefaultTransport
	http.DefaultTransport = parityDenyNetwork{}
	t.Cleanup(func() { http.DefaultTransport = old })
}

func parityFace(t *testing.T, store *palace.Store) (*Server, *tools.Registry) {
	t.Helper()
	log := slog.New(slog.DiscardHandler)
	names := []string{"palace_memory", "palace_maintenance"}
	r, _, missing := MountFamilies(names, FamilyDeps{Memory: store,
		Maintenance: palace.NewMaintenanceService(store, nil, nil, log)})
	if len(missing) != 0 {
		t.Fatal(missing)
	}
	return New(Options{Registry: r, Families: names, Label: "synthetic", FaceID: "synthetic",
		Access:             seam.PalaceFaceAccess{Default: seam.PalaceAccessWrite},
		ReadPermissionTier: fullPermissionTierReader(), RoleTools: testRoleTools,
		Policy: NewPolicy(seam.FaceConfig{Label: "synthetic"}, names), MaxResultChars: 1 << 20, Log: log}), r
}

func parityCall(t *testing.T, server *Server, name, args string) ToolsCallResult {
	t.Helper()
	var result ToolsCallResult
	decodeResult(t, handle(t, server, fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":%q,"arguments":%s}}`, name, args)), &result)
	return result
}

func TestPalaceParityFaceCatalogAndGlobalDefaultWitness(t *testing.T) {
	parityOffline(t)
	ctx := context.Background()
	store, err := palace.Open(ctx, t.TempDir(), "global", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	server, registry := parityFace(t, store)
	var listing ToolsListResult
	decodeResult(t, handle(t, server, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`), &listing)
	if len(listing.Tools) != 1 || listing.Tools[0].Name != "palace" {
		t.Fatalf("advertised tools: %+v", listing.Tools)
	}
	write := parityCall(t, server, "palace", `{"area":"memory","request":{"action":"save","memory":{"subject":"synthetic","content":"global effect"}}}`)
	if write.IsError {
		t.Fatalf("consolidated implicit write: %+v", write)
	}
	rows, err := store.Recent(ctx, "global", 25)
	if err != nil || len(rows) != 1 {
		t.Fatalf("durable global effect: %v %v", rows, err)
	}
	legacy := parityCall(t, server, "palace_memory", `{"action":"get","memory_id":1}`)
	if legacy.IsError {
		t.Fatalf("retained legacy dispatch: %+v", legacy)
	}
	if _, err := store.CreateDatabase(ctx, seam.PalaceDatabaseCreate{CommandID: "next", Name: "next"}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetDefault(ctx, "next"); err != nil {
		t.Fatal(err)
	}
	write = parityCall(t, server, "palace", `{"area":"memory","request":{"action":"save","memory":{"subject":"synthetic next","content":"live default"}}}`)
	if write.IsError {
		t.Fatalf("live default write: %+v", write)
	}
	rows, err = store.Recent(ctx, "next", 25)
	if err != nil || len(rows) != 1 {
		t.Fatalf("live default did not change: %v %v", rows, err)
	}
	// Role admission remains canonical under the consolidated name.
	server.opts.RoleTools = func(context.Context, string, *tools.Registry) (*tools.AdmittedTools, error) {
		return tools.ResolveAdmitted("test", []string{"palace_memory.get"}, registry.Definitions())
	}
	roleDenied := parityCall(t, server, "palace", `{"area":"memory","request":{"action":"save","memory":{"content":"must not run"}}}`)
	if !roleDenied.IsError || len(roleDenied.Content) == 0 || roleDenied.Content[0].Text == nil || !strings.Contains(*roleDenied.Content[0].Text, "ROLE-DENIED") {
		t.Fatalf("consolidated role denial: %+v", roleDenied)
	}
	server.opts.RoleTools = testRoleTools
	// Captured personal remains stronger than the global on the same registry.
	exec := tools.ExecutionContext{PersonalPalaceDatabase: "personal", PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierFull}}
	result, err := registry.Run(tools.WithExecutionContext(ctx, exec), tools.ToolCall{ID: "personal", Name: "palace_memory",
		Arguments: json.RawMessage(`{"action":"save","memory":{"subject":"personal","content":"personal effect"}}`)})
	if err != nil || result.IsError {
		t.Fatalf("personal precedence: %+v %v", result, err)
	}
	server.SetAccess(seam.PalaceFaceAccess{Default: seam.PalaceAccessNone}, 2)
	denied := parityCall(t, server, "palace", `{"area":"memory","request":{"action":"get","memory_id":1}}`)
	if !denied.IsError || len(denied.Content) == 0 || denied.Content[0].Text == nil || !strings.Contains(*denied.Content[0].Text, "next") {
		t.Fatalf("implicit target escaped face gate: %+v", denied)
	}
	t.Log("Observed MCP catalog palace only, retained legacy call, live global default write/readback, personal precedence and exact implicit-target denial; no listener")
}

func TestPalaceParityBulkRepairDurableWitness(t *testing.T) {
	parityOffline(t)
	ctx := context.Background()
	root := t.TempDir()
	store, err := palace.Open(ctx, root, "bulk", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	const count = 1000
	for i := 0; i < count; i++ {
		_, err := store.MutateMemory(ctx, seam.PalaceMemoryMutation{Database: "bulk", Action: "save", CommandID: fmt.Sprint("bulk-", i),
			Memory: seam.PalaceMemory{Content: strings.Repeat("synthetic content ", 30)}})
		if err != nil {
			t.Fatal(err)
		}
	}
	server, _ := parityFace(t, store)
	result := parityCall(t, server, "palace", `{"area":"maintenance","request":{"action":"repair","repair_action":"repair_subjects"}}`)
	if result.IsError || len(result.Content) != 1 {
		t.Fatalf("repair outcome: %+v", result)
	}
	if result.Content[0].Text == nil {
		t.Fatal("missing repair text")
	}
	raw := *result.Content[0].Text
	var wire struct {
		Receipt seam.PalaceMaintenanceRepairReceipt `json:"receipt"`
		Details struct {
			Truncated bool `json:"truncated"`
			Total     int  `json:"total_targets"`
			Returned  int  `json:"returned_targets"`
		} `json:"details"`
	}
	if err := json.Unmarshal([]byte(raw), &wire); err != nil {
		t.Fatal(err)
	}
	if len(raw) > 256<<10 || !wire.Details.Truncated || wire.Details.Total != count || wire.Details.Returned >= count ||
		wire.Receipt.Repaired != count || wire.Receipt.Outcome != "applied" || wire.Receipt.NextGeneration == nil {
		t.Fatalf("bounded outcome: bytes=%d %+v", len(raw), wire)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := palace.Open(ctx, root, "bulk", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	for _, id := range []int64{1, count} {
		row, err := reopened.Get(ctx, "bulk", id)
		if err != nil || row.Subject == "" {
			t.Fatalf("disk readback id=%d: %+v %v", id, row, err)
		}
	}
	t.Logf("Observed %d durable repairs, applied success, %d-byte bounded detail response, %d returned targets, reopened first/last subjects", count, len(raw), wire.Details.Returned)
}

func TestPalaceParityWorkspaceFailureWitness(t *testing.T) {
	parityOffline(t)
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".palace.toon"), []byte("profile: [secret-body\n"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{WorkspaceRoot: root, OperationID: "synthetic-workspace"})
	_, err := palacebootstrap.Handler(nil)(ctx, tools.ToolCall{ID: "bad-workspace", Arguments: json.RawMessage(`{"action":"bootstrap"}`)})
	if err == nil || !strings.Contains(err.Error(), "invalid YAML syntax") || !strings.Contains(err.Error(), "line") || strings.Contains(err.Error(), "secret-body") {
		t.Fatalf("workspace cause unsafe or unactionable: %v", err)
	}
	t.Logf("Observed safe workspace failure: %v", err)
}
