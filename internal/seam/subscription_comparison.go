package seam

import (
	"context"
	"time"
)

const (
	SchemaSubscriptionChargeRecord  = "gormlin.subscription.charge.record.v1"
	SchemaSubscriptionChargeHistory = "gormlin.subscription.charge.history.v1"
	SchemaSubscriptionPeriodCompare = "gormlin.subscription.period.compare.v1"
)

// SubscriptionPeriodScope is an exact configured account/vendor and explicit
// half-open UTC billing period. It does not imply provider-wide usage coverage.
type SubscriptionPeriodScope struct {
	AccountID   OpaqueID  `json:"account_id"`
	VendorID    string    `json:"vendor_id"`
	PeriodStart time.Time `json:"period_start"`
	PeriodEnd   time.Time `json:"period_end"`
}

type SubscriptionChargeEvidence struct {
	EvidenceID           OpaqueID  `json:"evidence_id"`
	CommandID            OpaqueID  `json:"command_id"`
	RecordedByPrincipal  OpaqueID  `json:"recorded_by_principal"`
	SupersedesEvidenceID OpaqueID  `json:"supersedes_evidence_id,omitempty"`
	AccountID            OpaqueID  `json:"account_id"`
	VendorID             string    `json:"vendor_id"`
	PeriodStart          time.Time `json:"period_start"`
	PeriodEnd            time.Time `json:"period_end"`
	Amount               string    `json:"amount"`
	Currency             string    `json:"currency"`
	EvidenceSource       string    `json:"evidence_source"`
	RecordedAt           time.Time `json:"recorded_at"`
}

type SubscriptionChargeRecordRequest struct {
	SubscriptionPeriodScope
	CommandID            OpaqueID `json:"command_id"`
	Amount               string   `json:"amount"`
	Currency             string   `json:"currency"`
	EvidenceSource       string   `json:"evidence_source"`
	SupersedesEvidenceID OpaqueID `json:"supersedes_evidence_id,omitempty"`
}

type SubscriptionChargeHistoryRequest struct {
	SubscriptionPeriodScope
	Limit  int    `json:"limit"`
	Cursor string `json:"cursor,omitempty"`
}

type SubscriptionChargeHistoryReply struct {
	SubscriptionPeriodScope
	Evidence   []SubscriptionChargeEvidence `json:"evidence"`
	NextCursor string                       `json:"next_cursor,omitempty"`
}

type SubscriptionPeriodCompareRequest struct {
	SubscriptionPeriodScope
}

type SubscriptionAPICurrencyValue struct {
	Currency               string     `json:"currency"`
	ServiceTier            string     `json:"service_tier"`
	ServiceTierBasis       string     `json:"service_tier_basis"`
	PricingSnapshotIDs     []OpaqueID `json:"pricing_snapshot_ids"`
	KnownSubtotal          string     `json:"known_subtotal"`
	PricedAttempts         int64      `json:"priced_attempts"`
	CompleteAmountAttempts int64      `json:"complete_amount_attempts"`
	PartialAmountAttempts  int64      `json:"partial_amount_attempts"`
	UnknownAmountAttempts  int64      `json:"unknown_amount_attempts"`
}

type SubscriptionPeriodComparisonReply struct {
	SubscriptionPeriodScope
	UsageRevision              string                         `json:"usage_revision"`
	UsageCapturedAt            time.Time                      `json:"usage_captured_at"`
	LocalUsageScanComplete     bool                           `json:"local_usage_scan_complete"`
	LocalObservationLimitation string                         `json:"local_observation_limitation"`
	ObservedAttempts           int64                          `json:"observed_attempts"`
	MismatchedAccountAttempts  int64                          `json:"mismatched_account_attempts"`
	MismatchedVendorAttempts   int64                          `json:"mismatched_vendor_attempts"`
	CompleteAttempts           int64                          `json:"complete_attempts"`
	PartialAttempts            int64                          `json:"partial_attempts"`
	UnknownAttempts            int64                          `json:"unknown_attempts"`
	HistoricalAttempts         int64                          `json:"historical_attempts"`
	Counters                   UsageCounters                  `json:"counters"`
	APIEquivalentAttempts      int64                          `json:"api_equivalent_attempts"`
	APIEquivalentUnknown       int64                          `json:"api_equivalent_unknown_attempts"`
	APIEquivalentByCurrency    []SubscriptionAPICurrencyValue `json:"api_equivalent_by_currency"`
	ChargeEvidence             *SubscriptionChargeEvidence    `json:"charge_evidence,omitempty"`
	ChargeEvidenceReason       string                         `json:"charge_evidence_reason,omitempty"`
}

// SubscriptionPeriodComparisonAuthority stores immutable operator-entered
// charge evidence and compares it with canonical local usage evidence.
type SubscriptionPeriodComparisonAuthority interface {
	RecordCharge(context.Context, SubscriptionChargeRecordRequest, OpaqueID) (SubscriptionChargeEvidence, error)
	ReadChargeHistory(context.Context, SubscriptionChargeHistoryRequest) (SubscriptionChargeHistoryReply, error)
	ComparePeriod(context.Context, SubscriptionPeriodCompareRequest) (SubscriptionPeriodComparisonReply, error)
}
