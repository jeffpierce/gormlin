package billing

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (h *Host) ReadReport(ctx context.Context, query seam.BillingReportQuery) (seam.BillingReportPage, error) {
	page := seam.BillingReportPage{Rows: []seam.BillingReportLine{}}
	limit, err := reportLimit(query.Limit)
	if err != nil {
		return page, err
	}
	if query.ReportID == "" {
		return page, reportProtocolError("missing_report_id", "A retained billing report ID is required.")
	}
	if h == nil || h.book == nil {
		return page, reportUnavailableError("usage_log_unavailable", "The retained billing report could not be read.")
	}
	full, ok := h.book.report(query.ReportID)
	if !ok {
		return page, reportUnavailableError("retained_report_missing", "The requested retained billing report is unavailable.")
	}
	report := full
	report.Rows, report.RowsOmitted = []seam.BillingRow{}, true
	if err := validateReportHeader(report, query.ReportID); err != nil || len(full.Rows) != full.RowCount {
		return page, reportUnavailableError("invalid_retained_report", "The retained billing report is invalid.")
	}
	start := 0
	if query.Cursor != "" {
		start, err = decodeReportCursor(query.Cursor, report)
		if err != nil {
			return page, err
		}
	}
	end := start + limit
	if end > len(full.Rows) {
		end = len(full.Rows)
	}
	for ordinal := start; ordinal < end; ordinal++ {
		if !validReportRow(full.Rows[ordinal], report) {
			return page, reportUnavailableError("invalid_retained_report", "The retained billing report rows are invalid.")
		}
		page.Rows = append(page.Rows, seam.BillingReportLine{Ordinal: ordinal, Row: full.Rows[ordinal]})
	}
	page.Report = report
	if end < len(full.Rows) {
		page.NextCursor = encodeReportCursor(report, end)
	}
	return page, nil
}

func validateReportHeader(report seam.BillingReport, requested seam.OpaqueID) error {
	if report.ID != requested || report.SourceDigest == "" || report.RowCount < 0 || !report.RowsOmitted ||
		len(report.Rows) != 0 || report.Rows == nil || report.Totals == nil || report.PageSHA256 == nil ||
		!validDayBucket(report.WindowStart, report.WindowEnd, reportWindow{start: report.WindowStart, end: report.WindowEnd}) {
		return errors.New("invalid billing report header")
	}
	return nil
}

func validReportRow(row seam.BillingRow, report seam.BillingReport) bool {
	if !validDayBucket(row.WindowStart, row.WindowEnd, reportWindow{start: report.WindowStart, end: report.WindowEnd}) ||
		!seam.ValidMoneyCurrency(row.Money.Currency) || row.Dimensions == nil {
		return false
	}
	normalized, err := NormalizeAmount(row.Money.Amount, false)
	return err == nil && normalized == row.Money.Amount
}

func reportProtocolError(kind, message string) seam.TypedError {
	return seam.TypedError{Code: seam.CodeProtocolUnqualified, Phase: seam.PhaseValidation,
		Retryability: seam.RetryNever, Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone,
		Presentation: seam.PresentationPolicyHold, Message: message,
		UnderlyingCause: seam.UnderlyingCause{Source: "billing-report-reader", Type: kind, Message: message}}
}

func reportUnavailableError(kind, message string) seam.TypedError {
	return seam.TypedError{Code: seam.CodeRouteUnavailable, Phase: seam.PhaseTransport,
		Retryability: seam.RetryExplicitPolicyOnly, Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone,
		Presentation: seam.PresentationTransient, Message: message,
		UnderlyingCause: seam.UnderlyingCause{Source: "billing-report-reader", Type: kind, Message: message}}
}
