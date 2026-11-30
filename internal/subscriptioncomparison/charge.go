package subscriptioncomparison

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usagelog"
)

var decimalAmount = regexp.MustCompile(`^(0|[1-9][0-9]*)(\.[0-9]+)?$`)
var currencyCode = regexp.MustCompile(`^[A-Z]{3}$`)

// RecordCharge appends the operator's charge as a line of the usage log.
func (s *Store) RecordCharge(ctx context.Context, request seam.SubscriptionChargeRecordRequest) (seam.SubscriptionChargeEvidence, error) {
	if err := s.ready(); err != nil {
		return seam.SubscriptionChargeEvidence{}, err
	}
	if !validScope(request.SubscriptionPeriodScope) || request.CommandID == "" ||
		len(request.Amount) > 64 || !decimalAmount.MatchString(request.Amount) || !currencyCode.MatchString(request.Currency) ||
		strings.TrimSpace(request.EvidenceSource) == "" || len(request.EvidenceSource) > 2048 {
		return seam.SubscriptionChargeEvidence{}, errors.New("subscription comparison: charge evidence is malformed")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadLocked()
	if request.SupersedesEvidenceID != "" && !s.supersedable(request) {
		s.slog.Info("subscription comparison: charge refused", "module", "subscriptioncomparison", "receipt", true,
			"account_id", request.AccountID, "supersedes", request.SupersedesEvidenceID, "decision", "invalid_revision")
		return seam.SubscriptionChargeEvidence{}, ErrInvalidRevision
	}
	item := seam.SubscriptionChargeEvidence{
		EvidenceID: seam.NewOpaqueID(), CommandID: request.CommandID,
		SupersedesEvidenceID: request.SupersedesEvidenceID, AccountID: request.AccountID, VendorID: request.VendorID,
		PeriodStart: request.PeriodStart.UTC(), PeriodEnd: request.PeriodEnd.UTC(), Amount: request.Amount,
		Currency: request.Currency, EvidenceSource: strings.TrimSpace(request.EvidenceSource), RecordedAt: time.Now().UTC(),
	}
	written, err := s.log.Append(usagelog.Line{Kind: usagelog.KindCharge, At: item.RecordedAt, Charge: &item})
	if err != nil {
		return seam.SubscriptionChargeEvidence{}, fmt.Errorf("subscription comparison: persist charge evidence: %w", err)
	}
	s.evidence = append(s.evidence, item)
	decision := "written"
	if !written {
		// The usage log holds the line and retries it; the charge itself is
		// recorded here and in memory, and the log names the loss.
		decision = "held_for_retry"
	}
	s.slog.Info("subscription comparison: charge recorded", "module", "subscriptioncomparison", "evidence_id", item.EvidenceID,
		"account_id", item.AccountID, "vendor_id", item.VendorID, "supersedes", item.SupersedesEvidenceID,
		"path", usagelog.Path(item.RecordedAt), "decision", decision)
	return item, nil
}

// supersedable reports whether the named evidence exists in exactly this
// scope and has not been superseded already. Caller holds s.mu.
func (s *Store) supersedable(request seam.SubscriptionChargeRecordRequest) bool {
	found := false
	for _, e := range s.evidence {
		if e.SupersedesEvidenceID == request.SupersedesEvidenceID {
			return false
		}
		if e.EvidenceID == request.SupersedesEvidenceID && sameScope(e, request.SubscriptionPeriodScope) {
			found = true
		}
	}
	return found
}

func sameScope(e seam.SubscriptionChargeEvidence, scope seam.SubscriptionPeriodScope) bool {
	return e.AccountID == scope.AccountID && e.VendorID == scope.VendorID &&
		e.PeriodStart.Equal(scope.PeriodStart) && e.PeriodEnd.Equal(scope.PeriodEnd)
}

func validScope(scope seam.SubscriptionPeriodScope) bool {
	return scope.AccountID != "" && len(scope.AccountID) <= 256 &&
		(scope.VendorID == seam.ProviderVendorOpenAI || scope.VendorID == seam.ProviderVendorAnthropic) &&
		utc(scope.PeriodStart) && utc(scope.PeriodEnd) && scope.PeriodEnd.After(scope.PeriodStart)
}

func utc(value time.Time) bool { return !value.IsZero() && value.Location() == time.UTC }
