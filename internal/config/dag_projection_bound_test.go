package config_test

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// QueryDAG passes the parent agent plus one id per task. Run
// 0ed9cac948ba96c67ffdb2e871e4f44e has 119 tasks on one agent: 120 ids, 1
// distinct agent. The bound must count distinct agents, so that read succeeds,
// while 34 distinct agents are still refused.
func TestSnapshotDAGAgentsBoundsDistinctAgents(t *testing.T) {
	ctx, root := context.Background(), t.TempDir()
	seed := config.Defaults().WithDataRoot(root)
	seed.BootstrapConfigPath = filepath.Join(root, "gormlin.json")
	a := open(t, ctx, root, seed, slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil)))
	defer a.Close()

	repeated := make([]seam.OpaqueID, 120)
	for i := range repeated {
		repeated[i] = "agent:prime:main"
	}
	_, rows, err := a.SnapshotDAGAgents(ctx, repeated)
	if err != nil {
		t.Fatalf("120 ids naming one agent refused: %v", err)
	}
	if len(rows) != 1 || rows[0].StandingAgentID != "agent:prime:main" {
		t.Fatalf("rows = %+v, want one row for agent:prime:main", rows)
	}

	distinct := make([]seam.OpaqueID, 34)
	for i := range distinct {
		distinct[i] = seam.OpaqueID(fmt.Sprintf("agent:test%02d:main", i))
	}
	if _, _, err := a.SnapshotDAGAgents(ctx, distinct); err == nil {
		t.Fatal("34 distinct agents accepted; want the projection bound refusal")
	}
	if _, rows, err := a.SnapshotDAGAgents(ctx, distinct[:33]); err != nil || len(rows) != 33 {
		t.Fatalf("33 distinct agents: rows=%d err=%v, want 33 rows", len(rows), err)
	}
}
