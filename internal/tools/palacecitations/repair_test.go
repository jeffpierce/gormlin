package palacecitations

// repair_test.go - the repair action through the real tool handler over a real
// temp-dir Palace store with more databases than a ViewSet's 16: dry run is the
// default and counts, apply without confirm refuses, apply with confirm writes,
// and drift over every database is empty afterwards.

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func TestRepairActionBackfillsOverEveryDatabase(t *testing.T) {
	ctx := seam.WithWriter(context.Background(), seam.WriterStamp{Kind: seam.WriterKindHostAPI})
	store, err := palace.Open(ctx, t.TempDir(), "prime", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	names := []string{"prime"}
	for i := 0; i < 17; i++ {
		name := fmt.Sprintf("db%02d", i)
		if _, err := store.CreateDatabase(ctx, seam.PalaceDatabaseCreate{CommandID: "c" + name, Name: name}); err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	if _, err := store.MutateMemory(ctx, seam.PalaceMemoryMutation{CommandID: "t", Database: "db00", Action: "save", Memory: seam.PalaceMemory{MemoryType: "note", Subject: "target", Content: "body"}}); err != nil {
		t.Fatal(err)
	}
	saved, err := store.MutateMemory(ctx, seam.PalaceMemoryMutation{CommandID: "s", Database: "prime", Action: "save", Memory: seam.PalaceMemory{MemoryType: "note", Subject: "cites db00:1", Content: "body"}})
	if err != nil || saved.CitationEdges == nil || saved.CitationEdges.Added != 1 {
		t.Fatalf("save citing db00:1 = %+v, %v; want one citation edge added", saved.CitationEdges, err)
	}
	handler := Handler(palace.NewCitationsService(store, slog.Default()))
	scope, _ := json.Marshal(names)
	call := func(args string) (tools.ToolResult, error) {
		return handler(ctx, tools.ToolCall{Name: FamilyName, Arguments: json.RawMessage(args)})
	}
	dry, err := call(`{"action":"repair","databases":` + string(scope) + `}`)
	if err != nil || !strings.Contains(dry.Content, `"dry_run":true`) || !strings.Contains(dry.Content, `"created":0`) {
		t.Fatalf("dry run over %d databases: %v\n%s", len(names), err, dry.Content)
	}
	if _, err := call(`{"action":"repair","databases":` + string(scope) + `,"dry_run":false}`); err == nil || !strings.Contains(err.Error(), "confirm") {
		t.Fatalf("apply without confirm: %v, want a refusal naming confirm", err)
	}
	applied, err := call(`{"action":"repair","databases":` + string(scope) + `,"dry_run":false,"confirm":true}`)
	if err != nil || !strings.Contains(applied.Content, `"applied":true`) {
		t.Fatalf("apply: %v\n%s", err, applied.Content)
	}
	drift, err := call(`{"action":"drift","databases":` + string(scope) + `}`)
	if err != nil || strings.Contains(drift.Content, `"resolution"`) {
		t.Fatalf("drift over %d databases after repair: %v\n%s", len(names), err, drift.Content)
	}
}
