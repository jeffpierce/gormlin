package billing

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usagelog"
)

func TestReadReportPagesRetainedRowsWithoutChangingHistory(t *testing.T) {
	ctx := context.Background()
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	host := &Host{book: newBook(usagelog.New(files, nil), slog.Default())}
	if err := seedReportReadRows(host.book); err != nil {
		t.Fatal(err)
	}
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
	reloaded := newBook(host.book.log, slog.Default())
	if _, ok := reloaded.report("report-1"); !ok {
		t.Fatal("the report written to the usage log was not replayed")
	}
}

func seedReportReadRows(b *book) error {
	start := time.Date(2026, 10, 19, 0, 0, 0, 0, time.UTC)
	report := seam.BillingReport{ID: "report-1", SourceDigest: "digest-1", WindowStart: start, ObservedAt: start,
		WindowEnd: start.AddDate(0, 0, 1), RowCount: 3, Rows: []seam.BillingRow{
			readTestRow(start, "0.1", "p0"), readTestRow(start, "0.2", "p1"), readTestRow(start, "-0.25", "p2"),
		}, PageSHA256: []string{"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}, Totals: []seam.BillingMoney{{Amount: "0.05", Currency: "USD"}}}
	return b.save(report)
}

func readTestRow(day time.Time, amount, project string) seam.BillingRow {
	return seam.BillingRow{WindowStart: day, WindowEnd: day.AddDate(0, 0, 1),
		Money: seam.BillingMoney{Amount: amount, Currency: "USD"}, Dimensions: map[string]string{"project_id": project}}
}

func typedErrorCode(err error, code seam.Code) bool {
	var typed seam.TypedError
	return errors.As(err, &typed) && typed.Code == code
}
