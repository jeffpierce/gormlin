package diaghost

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The shell's host-problem chip parses errors_after as a required integer
// from one counts-only query. Warnings are log lines for diagnosis, listed in
// Diagnostics, and are not counted for the person using the app.
// Previous-session rows are history and never count.
func TestHostDiagnosticsReplyCountsUnseenErrorsOnly(t *testing.T) {
	previous := filepath.Join(t.TempDir(), "gormlin.log.jsonl")
	if err := os.WriteFile(previous, []byte(`{"time":"2026-10-20T10:00:00Z","level":"WARN","msg":"old warning","module":"cli","session_id":"old"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ring := diag.NewRing()
	if err := ring.SeedPrevious(previous, diag.PreviousLogReadLimit); err != nil {
		t.Fatal(err)
	}
	log := slog.New(diag.NewRingHandler(ring))
	log.Warn("seen warning", "module", "cli")
	seen := int64(1)
	log.Warn("degraded", "module", "alerts")
	log.Error("failed", "module", "bridge")
	log.Warn("degraded again", "module", "browser")
	log.Info("routine", "module", "cli")

	limit := 0
	reply, err := New(ring, "session", previous).ReadHostDiagnostics(context.Background(),
		seam.HostDiagnosticsRequest{Limit: &limit, CountErrorsAfterSeq: &seen})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(reply)
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		Recent map[string]json.RawMessage `json:"recent"`
	}
	if err = json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	if _, counted := wire.Recent["warnings_after"]; string(wire.Recent["errors_after"]) != "1" || counted {
		t.Fatalf("counts after seq %d = errors %s, warnings counted %v, want 1 error and no warning count (wire %s)", seen,
			wire.Recent["errors_after"], counted, raw)
	}
}
