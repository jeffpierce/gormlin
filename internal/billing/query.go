package billing

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type reportWindow struct {
	start time.Time
	end   time.Time
}

func coverUTCDays(start, end time.Time) (reportWindow, error) {
	if start.IsZero() || end.IsZero() || !start.Before(end) {
		return reportWindow{}, errors.New("billing window must be a positive interval")
	}
	_, startOffset := start.Zone()
	_, endOffset := end.Zone()
	if startOffset != 0 || endOffset != 0 {
		return reportWindow{}, errors.New("billing window must use UTC")
	}
	start = start.UTC()
	end = end.UTC()
	windowStart := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, time.UTC)
	windowEnd := time.Date(end.Year(), end.Month(), end.Day(), 0, 0, 0, 0, time.UTC)
	if !end.Equal(windowEnd) {
		windowEnd = windowEnd.AddDate(0, 0, 1)
	}
	if !windowStart.Before(windowEnd) {
		windowEnd = windowStart.AddDate(0, 0, 1)
	}
	return reportWindow{start: windowStart, end: windowEnd}, nil
}

func sourceView(ctx context.Context, db *ledger.Ledger, source seam.BillingSourceConfig, digest string,
	window reportWindow, enabledKey, active bool, queueFull bool) (seam.BillingSourceView, bool, error) {
	view := seam.BillingSourceView{Source: source, State: "unavailable", Reason: "no_report", LastAttemptAt: nil, Report: nil}
	snapshot, err := readSourceSnapshot(ctx, db, source.ID, digest, formatTime(window.start), formatTime(window.end))
	if err != nil {
		return view, false, err
	}
	view.Report, view.LastAttemptAt = snapshot.Report, snapshot.LastAttempt
	if !source.Enabled {
		view.Reason = "source_disabled"
		if view.Report != nil {
			view.State = "stale"
		}
		return view, view.Report != nil, nil
	}
	if !enabledKey {
		view.Reason = "missing_credential"
		if view.Report != nil {
			view.State = "stale"
		}
		return view, view.Report != nil, nil
	}
	if snapshot.LastState == "failure" {
		view.Reason = snapshot.LastReason
		if view.Report != nil {
			view.State = "stale"
		}
		return view, view.Report != nil, nil
	}
	if snapshot.LastState == "success" && view.Report != nil {
		view.State, view.Reason = "available", ""
		return view, true, nil
	}
	if view.Report != nil {
		view.State, view.Reason = "available", ""
		return view, true, nil
	}
	if active || queueFull {
		view.State, view.Reason = "pending", "refresh_pending"
	}
	return view, false, nil
}

func envPresent(name string) bool {
	if name == "" {
		return false
	}
	value, ok := os.LookupEnv(name)
	return ok && strings.TrimSpace(value) != ""
}

func sourceDigest(source seam.BillingSourceConfig) (string, error) {
	encoded, err := json.Marshal(source)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}

func cloneSources(sources []seam.BillingSourceConfig) []seam.BillingSourceConfig {
	out := make([]seam.BillingSourceConfig, len(sources))
	for i, source := range sources {
		source.ProjectIDs = sortedCopy(source.ProjectIDs)
		source.APIKeyIDs = sortedCopy(source.APIKeyIDs)
		source.WorkspaceIDs = sortedCopy(source.WorkspaceIDs)
		out[i] = source
	}
	return out
}

func sortedCopy(values []string) []string {
	out := append([]string{}, values...)
	sort.Strings(out)
	return out
}

func refreshKey(sourceID, digest string, window reportWindow) string {
	return strings.Join([]string{sourceID, digest, formatTime(window.start), formatTime(window.end)}, "\x00")
}

type safeFailure interface{ BillingFailureCode() string }

func safeFailureCode(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "provider_transport_unavailable"
	}
	var failure safeFailure
	if errors.As(err, &failure) {
		switch failure.BillingFailureCode() {
		case "no_billing_evidence_source", "unsupported_billing_vendor", "unsupported_billing_scope",
			"provider_transport_unavailable", "provider_auth_rejected", "provider_rate_limited",
			"provider_http_error", "provider_response_too_large", "malformed_provider_report",
			"incomplete_provider_pagination", "provider_scope_unqualified":
			return failure.BillingFailureCode()
		}
	}
	return "provider_transport_unavailable"
}

func prepareReport(report seam.BillingReport, source seam.BillingSourceConfig, digest string, window reportWindow, now time.Time) (seam.BillingReport, error) {
	if report.SourceDigest != "" && report.SourceDigest != digest {
		return seam.BillingReport{}, errors.New("source digest mismatch")
	}
	if !report.WindowStart.Equal(window.start) || !report.WindowEnd.Equal(window.end) || !window.start.Before(window.end) {
		return seam.BillingReport{}, errors.New("report window mismatch")
	}
	if strings.TrimSpace(report.Endpoint) == "" || len(report.PageSHA256) == 0 || report.PageSHA256 == nil || report.Rows == nil {
		return seam.BillingReport{}, errors.New("incomplete report")
	}
	for _, page := range report.PageSHA256 {
		if len(page) != 64 {
			return seam.BillingReport{}, errors.New("invalid page hash")
		}
		if _, err := hex.DecodeString(page); err != nil {
			return seam.BillingReport{}, errors.New("invalid page hash")
		}
	}
	rows := make([]seam.BillingRow, len(report.Rows))
	for i, row := range report.Rows {
		if !validDayBucket(row.WindowStart, row.WindowEnd, window) || !seam.ValidMoneyCurrency(row.Money.Currency) {
			return seam.BillingReport{}, errors.New("invalid billing row")
		}
		amount, err := NormalizeAmount(row.Money.Amount, false)
		if err != nil {
			return seam.BillingReport{}, err
		}
		if row.Dimensions == nil {
			row.Dimensions = map[string]string{}
		}
		row.Money.Amount = amount
		row.WindowStart, row.WindowEnd = row.WindowStart.UTC(), row.WindowEnd.UTC()
		rows[i] = row
	}
	totals, err := TotalRows(rows)
	if err != nil {
		return seam.BillingReport{}, err
	}
	report.ID = seam.NewOpaqueID()
	report.Source = source
	report.SourceDigest = digest
	report.ObservedAt = now.UTC()
	report.WindowStart, report.WindowEnd = window.start, window.end
	report.PageSHA256 = append([]string{}, report.PageSHA256...)
	report.Rows = rows
	report.Totals = totals
	report.RowCount = len(rows)
	report.RowsOmitted = false
	return report, nil
}

func validDayBucket(start, end time.Time, window reportWindow) bool {
	if start.IsZero() || end.IsZero() || !start.Before(end) {
		return false
	}
	_, startOffset := start.Zone()
	_, endOffset := end.Zone()
	if startOffset != 0 || endOffset != 0 || start.Hour() != 0 || start.Minute() != 0 || start.Second() != 0 || start.Nanosecond() != 0 ||
		end.Hour() != 0 || end.Minute() != 0 || end.Second() != 0 || end.Nanosecond() != 0 {
		return false
	}
	return !start.Before(window.start) && !end.After(window.end)
}
