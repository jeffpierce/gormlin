package subscriptioncomparison

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usagelog"
)

// UsageLogRefusalError marks a charge that could not be confirmed saved.
// Its message is safe for the operator; the usage log receipt keeps the path
// and underlying filesystem cause.
type UsageLogRefusalError struct {
	Cause         error
	MayHaveLanded bool
}

func (e *UsageLogRefusalError) Error() string { return "usage log write refused: " + e.Cause.Error() }
func (e *UsageLogRefusalError) Unwrap() error { return e.Cause }
func (e *UsageLogRefusalError) OperatorMessage() string {
	cause := filestore.AppendCauseSummary(e.Cause)
	if cause == "in use by another program" {
		cause = "the usage log is in use by another program"
	}
	if e.MayHaveLanded {
		return "Could not confirm saved: " + cause + ". Retrying is safe."
	}
	return "Not saved: " + cause + ". Retrying is safe."
}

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
	item := seam.SubscriptionChargeEvidence{
		EvidenceID: seam.NewOpaqueID(), CommandID: request.CommandID,
		SupersedesEvidenceID: request.SupersedesEvidenceID, AccountID: request.AccountID, VendorID: request.VendorID,
		PeriodStart: request.PeriodStart.UTC(), PeriodEnd: request.PeriodEnd.UTC(), Amount: request.Amount,
		Currency: request.Currency, EvidenceSource: strings.TrimSpace(request.EvidenceSource), RecordedAt: time.Now().UTC(),
	}
	line := usagelog.Line{Kind: usagelog.KindCharge, At: item.RecordedAt, Charge: &item}
	for _, evidence := range s.evidence {
		if evidence.CommandID == request.CommandID {
			return evidence, nil
		}
	}
	foundLine, found, findErr := s.log.FindChargeCommandID(string(request.CommandID))
	if findErr != nil {
		cause := fmt.Errorf("check command idempotency: %w", findErr)
		refusal := s.log.RefuseRequired(line, cause, true)
		return seam.SubscriptionChargeEvidence{}, &UsageLogRefusalError{Cause: refusal, MayHaveLanded: true}
	}
	if found {
		s.evidence = append(s.evidence, *foundLine.Charge)
		return *foundLine.Charge, nil
	}
	if request.SupersedesEvidenceID != "" && !s.supersedable(request) {
		s.slog.Error("subscription comparison: charge refused", "module", "subscriptioncomparison", "path", usagelog.Path(item.RecordedAt),
			"account_id", request.AccountID, "supersedes", request.SupersedesEvidenceID,
			"decision", "refused", "cause", ErrInvalidRevision.Error(), "receipt", true)
		return seam.SubscriptionChargeEvidence{}, ErrInvalidRevision
	}
	err := s.log.AppendRequired(line)
	if err != nil {
		var required *usagelog.RequiredAppendError
		uncertain := errors.As(err, &required) && required.MayHaveLanded
		return seam.SubscriptionChargeEvidence{}, &UsageLogRefusalError{Cause: fmt.Errorf("subscription comparison: persist charge evidence: %w", err), MayHaveLanded: uncertain}
	}
	s.evidence = append(s.evidence, item)
	s.slog.Info("subscription comparison: charge recorded", "module", "subscriptioncomparison", "evidence_id", item.EvidenceID,
		"account_id", item.AccountID, "vendor_id", item.VendorID, "supersedes", item.SupersedesEvidenceID,
		"path", usagelog.Path(item.RecordedAt), "decision", "written")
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
