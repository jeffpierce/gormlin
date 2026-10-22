package billing

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (h *Host) ReadReport(ctx context.Context, query seam.BillingReportQuery) (seam.BillingReportPage, error) {
	page := seam.BillingReportPage{Rows: []seam.BillingReportLine{}}
	if ctx == nil {
		ctx = context.Background()
	}
	limit, err := reportLimit(query.Limit)
	if err != nil {
		return page, err
	}
	if query.ReportID == "" {
		return page, reportProtocolError("missing_report_id", "A retained billing report ID is required.")
	}
	if h == nil || h.db == nil {
		return page, reportUnavailableError("ledger_unavailable", "The retained billing report could not be read.")
	}
	tx, err := h.db.BeginRead(ctx)
	if err != nil {
		return page, reportUnavailableError("ledger_read_failed", "The retained billing report could not be read.")
	}
	defer tx.Close()
	var headerJSON, rowType string
	err = tx.QueryRow(ctx, `SELECT summary_json,json_type(report_json,'$.rows')
		FROM billing_reports WHERE report_id=?`, query.ReportID).Scan(&headerJSON, &rowType)
	if errors.Is(err, sql.ErrNoRows) {
		return page, reportUnavailableError("retained_report_missing", "The requested retained billing report is unavailable.")
	}
	if err != nil {
		return page, reportUnavailableError("ledger_read_failed", "The retained billing report could not be read.")
	}
	if rowType != "array" {
		return page, reportUnavailableError("invalid_retained_report", "The retained billing report is invalid.")
	}
	var report seam.BillingReport
	if err := json.Unmarshal([]byte(headerJSON), &report); err != nil {
		return page, reportUnavailableError("invalid_retained_report", "The retained billing report is invalid.")
	}
	if err := validateReportHeader(report, query.ReportID); err != nil {
		return page, reportUnavailableError("invalid_retained_report", "The retained billing report is invalid.")
	}
	start := 0
	if query.Cursor != "" {
		start, err = decodeReportCursor(query.Cursor, report)
		if err != nil {
			return page, err
		}
	}
	lines, hasMore, err := readReportRows(ctx, tx, report, start, limit)
	if err != nil {
		return page, err
	}
	page.Report = report
	page.Rows = lines
	if hasMore {
		page.NextCursor = encodeReportCursor(report, start+len(lines))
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

func readReportRows(ctx context.Context, tx *ledger.ReadTx, report seam.BillingReport, start, limit int) ([]seam.BillingReportLine, bool, error) {
	remaining := report.RowCount - start
	if remaining < 0 {
		return nil, false, reportUnavailableError("invalid_retained_report", "The retained billing report is invalid.")
	}
	wantRows := remaining
	if wantRows > limit {
		wantRows = limit
	}
	wantFetch := wantRows
	if remaining > limit {
		wantFetch++
	}
	rows, err := tx.Query(ctx, `SELECT je.key,je.value FROM billing_reports AS br,
		json_each(br.report_json,'$.rows') AS je
		WHERE br.report_id=? AND je.type='object' AND CAST(je.key AS INTEGER)>=?
		ORDER BY CAST(je.key AS INTEGER) LIMIT ?`, report.ID, start, limit+1)
	if err != nil {
		return nil, false, reportUnavailableError("ledger_read_failed", "The retained billing report rows could not be read.")
	}
	defer rows.Close()
	lines := make([]seam.BillingReportLine, 0, wantRows)
	fetched := 0
	for index := 0; rows.Next(); index++ {
		fetched++
		var ordinal int64
		var raw string
		if err := rows.Scan(&ordinal, &raw); err != nil || ordinal != int64(start+index) || index >= wantFetch {
			return nil, false, reportUnavailableError("invalid_retained_report", "The retained billing report rows are invalid.")
		}
		var row seam.BillingRow
		if err := json.Unmarshal([]byte(raw), &row); err != nil || !validReportRow(row, report) {
			return nil, false, reportUnavailableError("invalid_retained_report", "The retained billing report rows are invalid.")
		}
		if index < wantRows {
			lines = append(lines, seam.BillingReportLine{Ordinal: int(ordinal), Row: row})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, false, reportUnavailableError("ledger_read_failed", "The retained billing report rows are incomplete.")
	}
	if fetched != wantFetch || len(lines) != wantRows {
		return nil, false, reportUnavailableError("invalid_retained_report", "The retained billing report rows are incomplete.")
	}
	return lines, remaining > limit, nil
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
