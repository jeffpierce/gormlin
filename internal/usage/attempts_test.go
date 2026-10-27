package usage

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestAttemptsByIDReturnsOnlyExactNormalizedProjections(t *testing.T) {
	ctx := context.Background()
	db, err := homes.Open(filepath.Dir(filepath.Join(t.TempDir(), "usage.db")), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, _, err = db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	store := NewStore(db, nil)
	for _, id := range []seam.OpaqueID{"wanted", "other"} {
		if err := store.BeginAttempt(ctx, seam.UsageAttribution{AttemptID: id, OperationID: seam.OpaqueID(string(id) + "-op"),
			ConversationID: "conversation", SelectedBinding: seam.BindingCoordinate{AccountID: "account"},
			Metadata: seam.UsageBindingMetadata{VendorID: "vendor", BillingLaneID: "lane", IntendedClass: "subscription"}, AdmittedAt: time.Now().UTC()}); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.BeginAttempt(ctx, seam.UsageAttribution{AttemptID: "wanted-retry", OperationID: "wanted-op",
		ConversationID: "conversation", SelectedBinding: seam.BindingCoordinate{AccountID: "account"},
		Metadata: seam.UsageBindingMetadata{VendorID: "vendor", BillingLaneID: "lane", IntendedClass: "subscription"}, AdmittedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	views, err := store.AttemptsByID(ctx, []seam.OpaqueID{"wanted", "wanted", "missing"})
	if err != nil {
		t.Fatal(err)
	}
	if len(views) != 1 || views[0].Attribution.AttemptID != "wanted" || views[0].Coverage != "unknown" {
		t.Fatalf("exact attempt projection = %+v", views)
	}
	byOperation, err := store.AttemptsByOperation(ctx, "wanted-op")
	if err != nil {
		t.Fatal(err)
	}
	if len(byOperation) != 2 || byOperation[0].Attribution.OperationID != "wanted-op" || byOperation[1].Attribution.OperationID != "wanted-op" {
		t.Fatalf("operation attempt projection did not return the exact complete operation set: %+v", byOperation)
	}
}
