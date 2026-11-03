package seam

import (
	"context"
	"time"
)

// BillingSourceConfig contains references and explicit provider scope, never a key.
// It does not assert that an organization report belongs to one Gormlin lane.
type BillingSourceConfig struct {
	ID                    string   `json:"id"`
	Label                 string   `json:"label"`
	VendorID              string   `json:"vendor_id"`
	Enabled               bool     `json:"enabled"`
	CredentialEnvironment string   `json:"credential_environment"`
	OrganizationID        string   `json:"organization_id,omitempty"`
	ProjectIDs            []string `json:"project_ids,omitempty"`
	APIKeyIDs             []string `json:"api_key_ids,omitempty"`
	WorkspaceIDs          []string `json:"workspace_ids,omitempty"`
}

type BillingQuery struct {
	WindowStart time.Time   `json:"window_start"`
	WindowEnd   time.Time   `json:"window_end"`
	Filter      UsageFilter `json:"filter"`
}

// Amount is exact signed decimal currency units. Credits are not usage estimates.
type BillingMoney struct {
	Amount   string `json:"amount"`
	Currency string `json:"currency"`
}

type BillingRow struct {
	WindowStart time.Time         `json:"window_start"`
	WindowEnd   time.Time         `json:"window_end"`
	Money       BillingMoney      `json:"money"`
	Dimensions  map[string]string `json:"dimensions"`
}

// A report is one complete, revisable provider response across all its pages.
// Re-fetching creates a new immutable report; it never adds the old report again.
type BillingReport struct {
	ID                     OpaqueID            `json:"id"`
	PreviousReportID       OpaqueID            `json:"previous_report_id,omitempty"`
	Source                 BillingSourceConfig `json:"source"`
	SourceDigest           string              `json:"source_digest"`
	ObservedAt             time.Time           `json:"observed_at"`
	WindowStart            time.Time           `json:"window_start"`
	WindowEnd              time.Time           `json:"window_end"`
	Endpoint               string              `json:"endpoint"`
	ObservedOrganizationID string              `json:"observed_organization_id,omitempty"`
	OrganizationSHA256     string              `json:"organization_sha256,omitempty"`
	PageSHA256             []string            `json:"page_sha256"`
	Rows                   []BillingRow        `json:"rows"`
	RowCount               int                 `json:"row_count"`
	RowsOmitted            bool                `json:"rows_omitted"`
	Totals                 []BillingMoney      `json:"totals"`
	Finality               string              `json:"finality"`
	ExcludedScope          string              `json:"excluded_scope,omitempty"`
}

type BillingSourceView struct {
	Source        BillingSourceConfig `json:"source"`
	State         string              `json:"state"`
	Reason        string              `json:"reason"`
	LastAttemptAt *time.Time          `json:"last_attempt_at"`
	Report        *BillingReport      `json:"report"`
}

// Sources retain provider scope. They cannot be summed into a Gormlin cost or
// allocated to requests, agents, sessions or lanes without matching evidence.
type BillingSummary struct {
	AsOf    time.Time           `json:"as_of"`
	State   string              `json:"state"`
	Reason  string              `json:"reason"`
	Sources []BillingSourceView `json:"sources"`
}

type BillingReader interface {
	Summary(context.Context, BillingQuery) (BillingSummary, error)
}

// A billing query that arrives after Gormlin's shutdown began, or whose read
// fails because shutdown began under it, is refused with this read phase
// (BillingReadPhase() of the reader's error), and the usage reply's billing
// summary carries BillingReasonShuttingDown. It is not a fault.
const (
	BillingReadPhaseShuttingDown = "shutting_down"
	BillingReasonShuttingDown    = "billing_shutting_down"
)
