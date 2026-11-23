package subscriptioncomparison

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usagelog"
)

type stubUsage struct{ seam.UsageScopeSnapshotReader }
type stubValuer struct{ CapturedValuator }

// The store no longer replays the usage log when it is made (that was 300 ms of
// the boot on the lead's data); the first read or write folds the charges in,
// and a charge recorded after that is neither lost nor counted twice.
func TestChargeEvidenceLoadsOnFirstUseNotAtConstruction(t *testing.T) {
	ctx := context.Background()
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	h := &homes.Homes{Usage: usagelog.New(files, nil)}
	scope := seam.SubscriptionPeriodScope{AccountID: "acct", VendorID: seam.ProviderVendorOpenAI,
		PeriodStart: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), PeriodEnd: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}
	first := NewStore(h, stubUsage{}, stubValuer{})
	recorded, err := first.RecordCharge(ctx, seam.SubscriptionChargeRecordRequest{SubscriptionPeriodScope: scope,
		CommandID: "c1", Amount: "20.00", Currency: "USD", EvidenceSource: "receipt"})
	if err != nil {
		t.Fatal(err)
	}

	second := NewStore(h, stubUsage{}, stubValuer{})
	if second.loaded || len(second.evidence) != 0 {
		t.Fatalf("construction replayed the usage log: loaded=%v evidence=%d", second.loaded, len(second.evidence))
	}
	history, err := second.ReadChargeHistory(ctx, seam.SubscriptionChargeHistoryRequest{SubscriptionPeriodScope: scope, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(history.Evidence) != 1 || history.Evidence[0].EvidenceID != recorded.EvidenceID {
		t.Fatalf("history after the first use = %+v, want the one charge written before this store was made", history.Evidence)
	}
	revised, err := second.RecordCharge(ctx, seam.SubscriptionChargeRecordRequest{SubscriptionPeriodScope: scope,
		CommandID: "c2", Amount: "25.00", Currency: "USD", EvidenceSource: "corrected receipt", SupersedesEvidenceID: recorded.EvidenceID})
	if err != nil {
		t.Fatalf("revising the replayed charge: %v", err)
	}
	if latest, ok := second.latestCharge(scope); !ok || latest.EvidenceID != revised.EvidenceID || len(second.evidence) != 2 {
		t.Fatalf("latest charge = %+v ok=%v evidence=%d, want the revision and exactly two lines", latest, ok, len(second.evidence))
	}
}

// A record before any read must load first, or a revision of a charge from an
// earlier run would be refused as missing evidence.
func TestRecordChargeBeforeAnyReadStillSeesEarlierRunsCharges(t *testing.T) {
	ctx := context.Background()
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	h := &homes.Homes{Usage: usagelog.New(files, nil)}
	scope := seam.SubscriptionPeriodScope{AccountID: "acct", VendorID: seam.ProviderVendorOpenAI,
		PeriodStart: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), PeriodEnd: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}
	earlier, err := NewStore(h, stubUsage{}, stubValuer{}).RecordCharge(ctx, seam.SubscriptionChargeRecordRequest{SubscriptionPeriodScope: scope,
		CommandID: "c1", Amount: "20.00", Currency: "USD", EvidenceSource: "receipt"})
	if err != nil {
		t.Fatal(err)
	}
	later := NewStore(h, stubUsage{}, stubValuer{})
	if _, err := later.RecordCharge(ctx, seam.SubscriptionChargeRecordRequest{SubscriptionPeriodScope: scope,
		CommandID: "c2", Amount: "21.00", Currency: "USD", EvidenceSource: "fix", SupersedesEvidenceID: earlier.EvidenceID}); err != nil {
		t.Fatalf("revision of an earlier run's charge refused: %v", err)
	}
}
