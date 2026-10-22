package subscriptioncomparison

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var decimalAmount = regexp.MustCompile(`^(0|[1-9][0-9]*)(\.[0-9]+)?$`)
var currencyCode = regexp.MustCompile(`^[A-Z]{3}$`)

func (s *Store) RecordCharge(ctx context.Context, request seam.SubscriptionChargeRecordRequest, principal seam.OpaqueID) (seam.SubscriptionChargeEvidence, error) {
	if err := s.ready(); err != nil {
		return seam.SubscriptionChargeEvidence{}, err
	}
	if !validScope(request.SubscriptionPeriodScope) || principal == "" || request.CommandID == "" ||
		len(request.Amount) > 64 || !decimalAmount.MatchString(request.Amount) || !currencyCode.MatchString(request.Currency) ||
		strings.TrimSpace(request.EvidenceSource) == "" || len(request.EvidenceSource) > 2048 {
		return seam.SubscriptionChargeEvidence{}, errors.New("subscription comparison: charge evidence is malformed")
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return seam.SubscriptionChargeEvidence{}, err
	}
	defer tx.Rollback()
	prior, err := readByCommand(ctx, tx, principal, request.CommandID)
	if err == nil {
		if sameCommand(prior, request, principal) {
			return prior, tx.Commit()
		}
		return seam.SubscriptionChargeEvidence{}, ErrIdempotencyConflict
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return seam.SubscriptionChargeEvidence{}, err
	}
	if request.SupersedesEvidenceID != "" {
		if err = validateSupersession(ctx, tx, request); err != nil {
			return seam.SubscriptionChargeEvidence{}, err
		}
	}
	item := seam.SubscriptionChargeEvidence{
		EvidenceID: seam.NewOpaqueID(), CommandID: request.CommandID, RecordedByPrincipal: principal,
		SupersedesEvidenceID: request.SupersedesEvidenceID, AccountID: request.AccountID, VendorID: request.VendorID,
		PeriodStart: request.PeriodStart.UTC(), PeriodEnd: request.PeriodEnd.UTC(), Amount: request.Amount,
		Currency: request.Currency, EvidenceSource: strings.TrimSpace(request.EvidenceSource), RecordedAt: time.Now().UTC(),
	}
	raw, err := json.Marshal(item)
	if err != nil {
		return seam.SubscriptionChargeEvidence{}, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO subscription_charge_evidence
		(evidence_id,command_id,recorded_by_principal,account_id,vendor_id,period_start_ns,period_end_ns,recorded_ns,supersedes_evidence_id,amount,currency,evidence_source,evidence_json)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`, item.EvidenceID, item.CommandID, item.RecordedByPrincipal, item.AccountID,
		item.VendorID, item.PeriodStart.UnixNano(), item.PeriodEnd.UnixNano(), item.RecordedAt.UnixNano(),
		item.SupersedesEvidenceID, item.Amount, item.Currency, item.EvidenceSource, string(raw))
	if err != nil {
		return seam.SubscriptionChargeEvidence{}, fmt.Errorf("subscription comparison: persist charge evidence: %w", err)
	}
	if err = tx.Commit(); err != nil {
		return seam.SubscriptionChargeEvidence{}, err
	}
	return item, nil
}

func readByCommand(ctx context.Context, tx interface {
	QueryRow(context.Context, string, ...any) *sql.Row
}, principal, command seam.OpaqueID) (seam.SubscriptionChargeEvidence, error) {
	var raw string
	err := tx.QueryRow(ctx, `SELECT evidence_json FROM subscription_charge_evidence WHERE recorded_by_principal=? AND command_id=?`, principal, command).Scan(&raw)
	if err != nil {
		return seam.SubscriptionChargeEvidence{}, err
	}
	var item seam.SubscriptionChargeEvidence
	if err = json.Unmarshal([]byte(raw), &item); err != nil {
		return seam.SubscriptionChargeEvidence{}, errors.New("subscription comparison: retained charge evidence is malformed")
	}
	return item, nil
}

func sameCommand(old seam.SubscriptionChargeEvidence, request seam.SubscriptionChargeRecordRequest, principal seam.OpaqueID) bool {
	return old.RecordedByPrincipal == principal && old.CommandID == request.CommandID && old.AccountID == request.AccountID &&
		old.VendorID == request.VendorID && old.PeriodStart.Equal(request.PeriodStart) && old.PeriodEnd.Equal(request.PeriodEnd) &&
		old.Amount == request.Amount && old.Currency == request.Currency && old.EvidenceSource == strings.TrimSpace(request.EvidenceSource) &&
		old.SupersedesEvidenceID == request.SupersedesEvidenceID
}

func validateSupersession(ctx context.Context, tx interface {
	QueryRow(context.Context, string, ...any) *sql.Row
}, request seam.SubscriptionChargeRecordRequest) error {
	var count int
	err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM subscription_charge_evidence
		WHERE evidence_id=? AND account_id=? AND vendor_id=? AND period_start_ns=? AND period_end_ns=?`,
		request.SupersedesEvidenceID, request.AccountID, request.VendorID, request.PeriodStart.UnixNano(), request.PeriodEnd.UnixNano()).Scan(&count)
	if err != nil {
		return err
	}
	if count != 1 {
		return ErrInvalidRevision
	}
	err = tx.QueryRow(ctx, `SELECT COUNT(*) FROM subscription_charge_evidence WHERE supersedes_evidence_id=?`, request.SupersedesEvidenceID).Scan(&count)
	if err != nil {
		return err
	}
	if count != 0 {
		return ErrInvalidRevision
	}
	return nil
}

func validScope(scope seam.SubscriptionPeriodScope) bool {
	return scope.AccountID != "" && len(scope.AccountID) <= 256 &&
		(scope.VendorID == seam.ProviderVendorOpenAI || scope.VendorID == seam.ProviderVendorAnthropic) &&
		utc(scope.PeriodStart) && utc(scope.PeriodEnd) && scope.PeriodEnd.After(scope.PeriodStart)
}

func utc(value time.Time) bool { return !value.IsZero() && value.Location() == time.UTC }
