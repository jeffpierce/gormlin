package seam

import (
	"context"
	"time"
)

// UsageAccountPeriodQuery is an exact account/vendor and half-open UTC scope.
// It is deliberately independent of the interactive summary pagination cap.
type UsageAccountPeriodQuery struct {
	AccountID   OpaqueID  `json:"account_id"`
	VendorID    string    `json:"vendor_id"`
	WindowStart time.Time `json:"window_start"`
	WindowEnd   time.Time `json:"window_end"`
}

// UsageScopeSnapshot identifies the single ledger read snapshot consumed by a
// streaming account-period comparison. Attempts counts only exact vendor rows.
type UsageScopeSnapshot struct {
	AccountID                 OpaqueID  `json:"account_id"`
	VendorID                  string    `json:"vendor_id"`
	WindowStart               time.Time `json:"window_start"`
	WindowEnd                 time.Time `json:"window_end"`
	UsageRevision             string    `json:"usage_revision"`
	CapturedAt                time.Time `json:"captured_at"`
	Attempts                  int64     `json:"attempts"`
	MismatchedAccountAttempts int64     `json:"mismatched_account_attempts"`
	MismatchedVendorAttempts  int64     `json:"mismatched_vendor_attempts"`
}

// UsageScopeSnapshotReader streams canonical projections from one stable
// usage-ledger snapshot. The callback receives bounded batches; it must not
// retain the full period in memory.
type UsageScopeSnapshotReader interface {
	CaptureAccountPeriod(context.Context, UsageAccountPeriodQuery, func([]UsageAttemptView) error) (UsageScopeSnapshot, error)
}
