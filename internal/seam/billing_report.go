package seam

import "context"

const SchemaBillingReport = "gormlin.billing.report.v1"

type BillingReportQuery struct {
	ReportID OpaqueID `json:"report_id"`
	Cursor   string   `json:"cursor,omitempty"`
	Limit    int      `json:"limit,omitempty"`
}

// Ordinal is zero-based within this immutable report, not an account-wide ID.
type BillingReportLine struct {
	Ordinal int        `json:"ordinal"`
	Row     BillingRow `json:"row"`
}

type BillingReportPage struct {
	Report     BillingReport       `json:"report"`
	Rows       []BillingReportLine `json:"rows"`
	NextCursor string              `json:"next_cursor"`
}

type BillingReportReader interface {
	ReadReport(context.Context, BillingReportQuery) (BillingReportPage, error)
}
