package billing

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestReadReportPagesRetainedRowsWithoutChangingHistory(t *testing.T) {
	ctx := context.Background()
	db, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "billing-read.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := seedReportReadRows(ctx, db); err != nil {
		t.Fatal(err)
	}
	host := &Host{db: db}
	first, err := host.ReadReport(ctx, seam.BillingReportQuery{ReportID: "report-1", Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Rows) != 2 || first.Rows[0].Ordinal != 0 || first.Rows[1].Ordinal != 1 || first.NextCursor == "" {
		t.Fatalf("first page is not the ordered bounded page: %+v", first)
	}
	if !first.Report.RowsOmitted || first.Report.RowCount != 3 || len(first.Report.Rows) != 0 {
		t.Fatalf("reply did not keep compact header metadata: %+v", first.Report)
	}
	second, err := host.ReadReport(ctx, seam.BillingReportQuery{ReportID: "report-1", Cursor: first.NextCursor, Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Rows) != 1 || second.Rows[0].Ordinal != 2 || second.NextCursor != "" ||
		second.Rows[0].Row.Money.Amount != "-0.25" || second.Rows[0].Row.Dimensions["project_id"] != "p2" {
		t.Fatalf("second page changed retained row content: %+v", second)
	}
	if _, err := host.ReadReport(ctx, seam.BillingReportQuery{ReportID: "report-1", Cursor: "!"}); !typedErrorCode(err, seam.CodeProtocolUnqualified) {
		t.Fatalf("malformed cursor error = %v", err)
	}
	if _, err := host.ReadReport(ctx, seam.BillingReportQuery{ReportID: "missing"}); !typedErrorCode(err, seam.CodeRouteUnavailable) {
		t.Fatalf("missing report error = %v", err)
	}
	read, err := db.BeginRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	var count int
	if err := read.QueryRow(ctx, `SELECT count(*) FROM billing_reports`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("read changed retained report history: count=%d err=%v", count, err)
	}
}

func seedReportReadRows(ctx context.Context, db *ledger.Ledger) error {
	write, err := db.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer write.Rollback()
	if _, err := write.Exec(ctx, `CREATE TABLE billing_reports(report_id TEXT PRIMARY KEY, report_json TEXT NOT NULL, summary_json TEXT NOT NULL)`); err != nil {
		return err
	}
	start := time.Date(2026, 10, 19, 0, 0, 0, 0, time.UTC)
	report := seam.BillingReport{ID: "report-1", SourceDigest: "digest-1", WindowStart: start,
		WindowEnd: start.AddDate(0, 0, 1), RowCount: 3, Rows: []seam.BillingRow{
			readTestRow(start, "0.1", "p0"), readTestRow(start, "0.2", "p1"), readTestRow(start, "-0.25", "p2"),
		}, PageSHA256: []string{"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}, Totals: []seam.BillingMoney{{Amount: "0.05", Currency: "USD"}}}
	full, err := json.Marshal(report)
	if err != nil {
		return err
	}
	header := report
	header.Rows = []seam.BillingRow{}
	header.RowsOmitted = true
	compact, err := json.Marshal(header)
	if err != nil {
		return err
	}
	if _, err = write.Exec(ctx, `INSERT INTO billing_reports(report_id,report_json,summary_json) VALUES(?,?,?)`, report.ID, string(full), string(compact)); err != nil {
		return err
	}
	return write.Commit()
}

func readTestRow(day time.Time, amount, project string) seam.BillingRow {
	return seam.BillingRow{WindowStart: day, WindowEnd: day.AddDate(0, 0, 1),
		Money: seam.BillingMoney{Amount: amount, Currency: "USD"}, Dimensions: map[string]string{"project_id": project}}
}

func typedErrorCode(err error, code seam.Code) bool {
	var typed seam.TypedError
	return errors.As(err, &typed) && typed.Code == code
}
