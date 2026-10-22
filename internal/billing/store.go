package billing

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type sourceSnapshot struct {
	Report      *seam.BillingReport
	LastAttempt *time.Time
	LastState   string
	LastReason  string
}

func readSourceSnapshot(ctx context.Context, db *ledger.Ledger, sourceID, digest, start, end string) (sourceSnapshot, error) {
	var out sourceSnapshot
	tx, err := db.BeginRead(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Close()
	var raw sql.NullString
	err = tx.QueryRow(ctx, `SELECT summary_json FROM billing_reports
		WHERE source_id=? AND source_digest=? AND window_start=? AND window_end=?
		ORDER BY observed_ns DESC, report_id DESC LIMIT 1`, sourceID, digest, start, end).Scan(&raw)
	if err == nil && raw.Valid {
		var report seam.BillingReport
		if err = json.Unmarshal([]byte(raw.String), &report); err != nil {
			return out, fmt.Errorf("decode billing report")
		}
		if report.Rows == nil || report.Totals == nil || report.PageSHA256 == nil {
			return out, errors.New("stored billing report has missing arrays")
		}
		out.Report = &report
	} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	var attempt string
	err = tx.QueryRow(ctx, `SELECT attempted_at,state,reason FROM billing_observations
		WHERE source_id=? AND source_digest=? AND window_start=? AND window_end=?
		ORDER BY attempted_ns DESC, observation_id DESC LIMIT 1`, sourceID, digest, start, end).Scan(&attempt, &out.LastState, &out.LastReason)
	if err == nil {
		parsed, parseErr := time.Parse(time.RFC3339Nano, attempt)
		if parseErr != nil {
			return out, errors.New("stored billing observation time is invalid")
		}
		out.LastAttempt = &parsed
	} else if !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	return out, nil
}

func saveReport(ctx context.Context, db *ledger.Ledger, report seam.BillingReport) error {
	tx, err := db.BeginWrite(ctx)
	if err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	var previous, previousSummary string
	err = tx.QueryRow(ctx, `SELECT report_id,summary_json FROM billing_reports
		WHERE source_id=? AND source_digest=? AND window_start=? AND window_end=?
		ORDER BY observed_ns DESC, report_id DESC LIMIT 1`, report.Source.ID, report.SourceDigest,
		formatTime(report.WindowStart), formatTime(report.WindowEnd)).Scan(&previous, &previousSummary)
	if err == nil && previousSummary != "" {
		var prior seam.BillingReport
		if err = json.Unmarshal([]byte(previousSummary), &prior); err != nil {
			return errors.New("decode prior billing summary")
		}
		if prior.ObservedOrganizationID != "" && report.ObservedOrganizationID != "" &&
			prior.ObservedOrganizationID != report.ObservedOrganizationID {
			previous = ""
		}
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if errors.Is(err, sql.ErrNoRows) {
		previous = ""
	}
	report.PreviousReportID = seam.OpaqueID(previous)
	encoded, err := json.Marshal(report)
	if err != nil {
		return errors.New("encode billing report")
	}
	summary := report
	summary.Rows = []seam.BillingRow{}
	summary.RowsOmitted = true
	compact, err := json.Marshal(summary)
	if err != nil {
		return errors.New("encode billing summary")
	}
	if _, err = tx.Exec(ctx, `INSERT INTO billing_reports
		(report_id,source_id,source_digest,window_start,window_end,observed_at,observed_ns,previous_report_id,report_json,summary_json)
		VALUES(?,?,?,?,?,?,?,?,?,?)`, report.ID, report.Source.ID, report.SourceDigest,
		formatTime(report.WindowStart), formatTime(report.WindowEnd), formatTime(report.ObservedAt), report.ObservedAt.UnixNano(),
		previous, string(encoded), string(compact)); err != nil {
		return err
	}
	if err = insertObservation(ctx, tx, report.Source.ID, report.SourceDigest,
		formatTime(report.WindowStart), formatTime(report.WindowEnd), report.ObservedAt,
		"success", "", string(report.ID)); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	committed = true
	return nil
}

func saveFailure(ctx context.Context, db *ledger.Ledger, source seam.BillingSourceConfig, digest, start, end, reason string, at time.Time) error {
	tx, err := db.BeginWrite(ctx)
	if err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	var prior string
	err = tx.QueryRow(ctx, `SELECT report_id FROM billing_reports
		WHERE source_id=? AND source_digest=? AND window_start=? AND window_end=?
		ORDER BY observed_ns DESC, report_id DESC LIMIT 1`, source.ID, digest, start, end).Scan(&prior)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err = insertObservation(ctx, tx, source.ID, digest, start, end, at, "failure", reason, prior); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	committed = true
	return nil
}

func insertObservation(ctx context.Context, tx *ledger.WriteTx, sourceID, digest, start, end string, at time.Time, state, reason, reportID string) error {
	_, err := tx.Exec(ctx, `INSERT INTO billing_observations
		(observation_id,source_id,source_digest,window_start,window_end,attempted_at,attempted_ns,state,reason,report_id)
		VALUES(?,?,?,?,?,?,?,?,?,?)`, seam.NewOpaqueID(), sourceID, digest, start, end,
		formatTime(at), at.UnixNano(), state, reason, reportID)
	return err
}

func formatTime(value time.Time) string { return value.UTC().Format(time.RFC3339Nano) }
