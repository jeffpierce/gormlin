package palacememory

import (
	"context"
	"encoding/json"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func TestCapturedPersonalDatabaseRoutesRealMemoryWrites(t *testing.T) {
	ctx := context.Background()
	store, err := palace.Open(ctx, t.TempDir(), "global", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateDatabase(ctx, seam.PalaceDatabaseCreate{CommandID: "create-personal", Name: "personal"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateDatabase(ctx, seam.PalaceDatabaseCreate{CommandID: "create-explicit", Name: "explicit"}); err != nil {
		t.Fatal(err)
	}
	call := func(exec tools.ExecutionContext, args string) (tools.ToolResult, error) {
		return Handler(store)(tools.WithExecutionContext(ctx, exec), tools.ToolCall{Arguments: json.RawMessage(args)})
	}
	save := func(exec tools.ExecutionContext, args string) string {
		t.Helper()
		result, callErr := call(exec, args)
		if callErr != nil {
			t.Fatal(callErr)
		}
		var wire mutationResult
		decodeJSONBlock(t, result, &wire)
		return wire.Database
	}
	if got := save(tools.ExecutionContext{PersonalPalaceDatabase: "personal"},
		`{"action":"save","command_id":"personal-write","memory":{"subject":"personal","content":"saved"}}`); got != "personal" {
		t.Fatalf("omitted database wrote to %q, want captured personal", got)
	}
	if got := save(tools.ExecutionContext{PersonalPalaceDatabase: "personal"},
		`{"action":"save","database":"explicit","command_id":"explicit-write","memory":{"subject":"explicit","content":"saved"}}`); got != "explicit" {
		t.Fatalf("explicit database wrote to %q, want explicit", got)
	}
	// the project lead, 2026-11-10: an agent creates a database by writing a memory to it.
	if got := save(tools.ExecutionContext{}, `{"action":"save","database":"brand-new","memory":{"subject":"first","content":"creates it"}}`); got != "brand-new" {
		t.Fatalf("first write to a new name wrote to %q, want brand-new", got)
	}
	if got := save(tools.ExecutionContext{PersonalPalaceDatabase: "new-personal"}, `{"action":"save","memory":{"subject":"first","content":"creates it"}}`); got != "new-personal" {
		t.Fatalf("first write to a new personal database wrote to %q", got)
	}
	// An edit, a delete and an unusable name never create.
	for _, args := range []string{
		`{"action":"save","database":"never-made","memory_id":5,"memory":{"content":"edit"}}`,
		`{"action":"delete","database":"never-made","memory_id":5}`,
		`{"action":"save","database":"bad/name","memory":{"content":"x"}}`,
	} {
		if _, err = call(tools.ExecutionContext{}, args); err == nil {
			t.Fatalf("%s succeeded", args)
		}
	}
	entries, _, err := store.Databases(ctx)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, entry := range entries {
		names[entry.Name] = true
	}
	if !names["brand-new"] || !names["new-personal"] || names["never-made"] || names["bad/name"] {
		t.Fatalf("catalog after first writes = %v", names)
	}
}
