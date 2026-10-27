package subscriptioncomparison

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usagelog"
)

type unusedUsage struct{}

func (unusedUsage) CaptureAccountPeriod(context.Context, seam.UsageAccountPeriodQuery, func([]seam.UsageAttemptView) error) (seam.UsageScopeSnapshot, error) {
	return seam.UsageScopeSnapshot{}, errors.New("not used")
}

type unusedValuator struct{}

func (unusedValuator) ValueCapturedAttempts(context.Context, []seam.UsageAttemptView) (seam.UsageValuationReply, error) {
	return seam.UsageValuationReply{}, errors.New("not used")
}

func TestChargeRevisionAndPagedHistorySurvivesRestart(t *testing.T) {
	ctx := context.Background()
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(usagelog.New(files, nil), nil, unusedUsage{}, unusedValuator{})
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
	correction := request
	correction.CommandID = "command-2"
	correction.Amount = "22.00"
	correction.SupersedesEvidenceID = first.EvidenceID
	second, err := store.RecordCharge(ctx, correction, principal)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.RecordCharge(ctx, correction, principal); !errors.Is(err, ErrInvalidRevision) {
		t.Fatalf("second revision of the same evidence error=%v", err)
	}
	store = NewStore(usagelog.New(files, nil), nil, unusedUsage{}, unusedValuator{})
	page, err := store.ReadChargeHistory(ctx, seam.SubscriptionChargeHistoryRequest{SubscriptionPeriodScope: request.SubscriptionPeriodScope, Limit: 1})
	if err != nil || len(page.Evidence) != 1 || page.Evidence[0].EvidenceID != second.EvidenceID || page.NextCursor == "" {
		t.Fatalf("first page=%+v err=%v", page, err)
	}
	last, err := store.ReadChargeHistory(ctx, seam.SubscriptionChargeHistoryRequest{SubscriptionPeriodScope: request.SubscriptionPeriodScope, Limit: 1, Cursor: page.NextCursor})
	if err != nil || len(last.Evidence) != 1 || last.Evidence[0].EvidenceID != first.EvidenceID || last.NextCursor != "" {
		t.Fatalf("second page=%+v err=%v", last, err)
	}
}
