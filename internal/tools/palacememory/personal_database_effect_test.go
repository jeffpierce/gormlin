package palacememory

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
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
		return wire.Receipt.Database
	}
	if got := save(tools.ExecutionContext{PersonalPalaceDatabase: "personal"},
		`{"action":"save","command_id":"personal-write","memory":{"subject":"personal","content":"saved"}}`); got != "personal" {
		t.Fatalf("omitted database wrote to %q, want captured personal", got)
	}
	if got := save(tools.ExecutionContext{PersonalPalaceDatabase: "personal"},
		`{"action":"save","database":"explicit","command_id":"explicit-write","memory":{"subject":"explicit","content":"saved"}}`); got != "explicit" {
		t.Fatalf("explicit database wrote to %q, want explicit", got)
	}
	_, err = call(tools.ExecutionContext{PersonalPalaceDatabase: "missing-personal"},
		`{"action":"save","command_id":"unknown-personal-write","memory":{"subject":"must fail","content":"no create"}}`)
	if err == nil || !strings.Contains(err.Error(), string(seam.CodeRouteUnavailable)) {
		t.Fatalf("unknown personal database error = %v, want honest unavailable failure", err)
	}
	entries, _, err := store.Databases(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name == "missing-personal" {
			t.Fatal("tool call auto-created the unknown personal database")
		}
	}
}
