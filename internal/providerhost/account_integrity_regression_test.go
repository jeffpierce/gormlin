package providerhost

import (
	"reflect"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/provider/compatdialect"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
)

func TestRemoveAccountPreservesUnrelatedUnusedPayer(t *testing.T) {
	state := config.ProviderState{Desired: providerconfig.Desired{
		Accounts: []providerconfig.Account{{ID: "removed"}, {ID: "kept"}},
		Routes: []providerconfig.Route{
			{ID: "r1", AccountID: "removed", BillingLaneID: "exclusive"},
			{ID: "r2", AccountID: "removed", BillingLaneID: "shared"},
			{ID: "r3", AccountID: "kept", BillingLaneID: "shared"},
		},
		BillingLanes: []providerconfig.BillingLane{{ID: "unrelated"}, {ID: "exclusive"}, {ID: "shared"}},
		DisplayOrder: []string{"unrelated", "exclusive", "shared", "removed", "kept"},
	}}
	removeAccountGraph(&state, "removed")
	if got := state.Desired.BillingLanes; len(got) != 2 || got[0].ID != "unrelated" || got[1].ID != "shared" {
		t.Fatalf("scoped removal lost unrelated/shared payer: %+v", got)
	}
	if !reflect.DeepEqual(state.Desired.DisplayOrder, []string{"unrelated", "shared", "kept"}) {
		t.Fatalf("display order lost unrelated entries: %+v", state.Desired.DisplayOrder)
	}
}

func TestProbeMergePreservesConcurrentUnobservedFields(t *testing.T) {
	before := compatdialect.Dialect{}.Normalize()
	current := before
	current.ToolCalling = compatdialect.Declare(compatdialect.Unsupported)
	observed := compatdialect.Dialect{ModelListing: compatdialect.Observe(compatdialect.Supported)}
	merged, conflict := mergeProbeObservation(before, current, observed)
	if conflict || merged.ToolCalling != current.ToolCalling || merged.ModelListing != observed.ModelListing {
		t.Fatalf("observation overwrote unrelated concurrent edit: %+v conflict=%v", merged, conflict)
	}
	current.ModelListing = compatdialect.Declare(compatdialect.Unsupported)
	merged, conflict = mergeProbeObservation(before, current, observed)
	if !conflict || merged != current {
		t.Fatal("concurrent edit to observed field was overwritten")
	}
}
