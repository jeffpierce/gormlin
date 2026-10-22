package subscriptioncomparison

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type unusedUsage struct{}

func (unusedUsage) CaptureAccountPeriod(context.Context, seam.UsageAccountPeriodQuery, func([]seam.UsageAttemptView) error) (seam.UsageScopeSnapshot, error) {
	return seam.UsageScopeSnapshot{}, errors.New("not used")
}

type unusedValuator struct{}

func (unusedValuator) ValueCapturedAttempts(context.Context, []seam.UsageAttemptView) (seam.UsageValuationReply, error) {
	return seam.UsageValuationReply{}, errors.New("not used")
}

func TestChargeRetryRevisionAndPagedHistory(t *testing.T) {
	ctx := context.Background()
	db, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "period.sqlite"), slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range Migration().SQL {
		if _, err = tx.Exec(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	store := NewStore(db, unusedUsage{}, unusedValuator{})
	start := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 1, 0)
	request := seam.SubscriptionChargeRecordRequest{SubscriptionPeriodScope: seam.SubscriptionPeriodScope{
		AccountID: "acct-1", VendorID: seam.ProviderVendorAnthropic, PeriodStart: start, PeriodEnd: end,
	}, CommandID: "command-1", Amount: "20.00", Currency: "USD", EvidenceSource: "provider invoice row 4"}
	principal := seam.OpaqueID("operator-1")
	first, err := store.RecordCharge(ctx, request, principal)
	if err != nil {
		t.Fatal(err)
	}
	retry, err := store.RecordCharge(ctx, request, principal)
	if err != nil || retry.EvidenceID != first.EvidenceID {
		t.Fatalf("retry=%+v err=%v", retry, err)
	}
	conflict := request
	conflict.Amount = "21.00"
	if _, err = store.RecordCharge(ctx, conflict, principal); !errors.Is(err, ErrIdempotencyConflict) {
		t.Fatalf("changed command payload error=%v", err)
	}
	correction := request
	correction.CommandID = "command-2"
	correction.Amount = "22.00"
	correction.SupersedesEvidenceID = first.EvidenceID
	second, err := store.RecordCharge(ctx, correction, principal)
	if err != nil {
		t.Fatal(err)
	}
	page, err := store.ReadChargeHistory(ctx, seam.SubscriptionChargeHistoryRequest{SubscriptionPeriodScope: request.SubscriptionPeriodScope, Limit: 1})
	if err != nil || len(page.Evidence) != 1 || page.Evidence[0].EvidenceID != second.EvidenceID || page.NextCursor == "" {
		t.Fatalf("first page=%+v err=%v", page, err)
	}
	last, err := store.ReadChargeHistory(ctx, seam.SubscriptionChargeHistoryRequest{SubscriptionPeriodScope: request.SubscriptionPeriodScope, Limit: 1, Cursor: page.NextCursor})
	if err != nil || len(last.Evidence) != 1 || last.Evidence[0].EvidenceID != first.EvidenceID || last.NextCursor != "" {
		t.Fatalf("second page=%+v err=%v", last, err)
	}
}
