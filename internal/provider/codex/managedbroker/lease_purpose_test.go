package managedbroker

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/provider/codex/managedhome"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Keep the broker participant purpose and the native-home lease wire aligned.
// This uses a real temporary home and the accepted Spec.Kind value; it does
// not launch Codex or contact a provider.
func TestContextCompactionBrokerPurposeAcceptedByManagedHome(t *testing.T) {
	ctx := context.Background()
	manager, err := managedhome.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	affinity, err := seam.NewCodexAccountHomeAffinity("broker-compaction-purpose-regression")
	if err != nil {
		t.Fatal(err)
	}
	home, err := manager.Prepare(ctx, affinity)
	if err != nil {
		t.Fatal(err)
	}
	spec := Spec{Kind: managedhome.PurposeContextCompaction}
	lease, err := home.AcquireAtomicJob(ctx, spec.Kind)
	if err != nil {
		t.Fatalf("broker Spec.Kind did not acquire a native-home lease: %v", err)
	}
	if err := lease.Abandon(); err != nil {
		t.Fatalf("close isolated lease: %v", err)
	}
}
