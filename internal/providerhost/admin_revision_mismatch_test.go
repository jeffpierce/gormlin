package providerhost

import (
	"bytes"
	"context"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestReadProviderTopologyReportsRevisionMismatchWithoutStaleRefusal(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	var output bytes.Buffer
	log := slog.New(slog.NewTextHandler(&output, &slog.HandlerOptions{Level: slog.LevelDebug}))
	h, err := homes.Open(root, log)
	if err != nil {
		t.Fatal(err)
	}
	state, err := config.BuildProviderState(providerconfig.Desired{SchemaVersion: providerconfig.SchemaVersion}, map[string]int{}, providerconfig.DefaultRegistry())
	if err != nil {
		t.Fatalf("build empty provider state: %v", err)
	}
	seed := config.Defaults().WithDataRoot(filepath.Clean(root))
	seed.Providers = &state
	authority, err := config.OpenAuthorityWithOptions(ctx, h, seed, config.InitialSeedOptions{}, log)
	if err != nil {
		t.Fatalf("open config authority: %v", err)
	}
	defer authority.Close()
	runtime := providerruntime.New(providerruntime.Options{Logger: log})
	defer runtime.Close()
	candidate, err := runtime.PrepareRoutes(1, nil, nil, nil)
	if err != nil {
		t.Fatalf("prepare active runtime revision: %v", err)
	}
	if _, err := runtime.Activate(ctx, 0, candidate, func(context.Context, providerruntime.ActivationProposal) (providerruntime.CommitState, error) {
		return providerruntime.Committed, nil
	}); err != nil {
		t.Fatalf("activate runtime revision: %v", err)
	}
	if _, err := authority.ApplyDebugModules([]string{"bridge"}); err != nil {
		t.Fatalf("advance config revision: %v", err)
	}

	topology, err := NewAdminReader(authority, &Resources{Runtime: runtime}, log).ReadProviderTopology(ctx)
	if err != nil {
		t.Fatalf("Admin topology read refused: %v", err)
	}
	if topology.RuntimeState != seam.TopologyStateRevisionMismatch || topology.ConfigRevision != 2 || topology.RuntimeRevision != 1 {
		t.Fatalf("Admin topology state = %q config=%d runtime=%d", topology.RuntimeState, topology.ConfigRevision, topology.RuntimeRevision)
	}
	line := output.String()
	if !strings.Contains(line, "provider topology runtime revision differs") || !strings.Contains(line, "cause=topology_runtime_revision_mismatch") || !strings.Contains(line, "receipt=true") {
		t.Fatalf("real Admin topology route omitted its receipt log: %s", line)
	}
}
