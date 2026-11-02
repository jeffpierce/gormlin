package palacebackup

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// The one call shape copies the Palace directory through the real Store; any other
// shape, and a missing service, refuse with their cause.
func TestBackupToolHasOneCallShape(t *testing.T) {
	ctx := context.Background()
	store, err := palace.Open(ctx, t.TempDir(), "main", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	call := func(args string) (tools.ToolResult, error) {
		return Handler(store)(ctx, tools.ToolCall{Name: FamilyName, Arguments: json.RawMessage(args)})
	}
	result, err := call(`{"action":"backup"}`)
	if err != nil || !strings.Contains(result.Content, "backups") {
		t.Fatalf("backup = %+v, %v", result, err)
	}
	for _, bad := range []string{`{"action":"restore"}`, `{"action":"backup","target_dir":"x"}`, `{"action":"backup"}{}`, `{}`} {
		if _, err := call(bad); err == nil {
			t.Fatalf("%s was accepted", bad)
		}
	}
	if _, err := Handler(nil)(ctx, tools.ToolCall{Name: FamilyName, Arguments: json.RawMessage(`{"action":"backup"}`)}); err == nil {
		t.Fatal("a nil service backed up")
	}
}
