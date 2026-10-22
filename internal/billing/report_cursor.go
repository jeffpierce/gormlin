package billing

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	reportPageDefault = 50
	reportPageMaximum = 100
	maxReportCursor   = 1024
)

type reportCursor struct {
	Version      int    `json:"v"`
	ReportID     string `json:"report_id"`
	SourceDigest string `json:"source_digest"`
	RowCount     int    `json:"row_count"`
	NextOrdinal  int    `json:"next_ordinal"`
}

func reportLimit(limit int) (int, error) {
	if limit == 0 {
		return reportPageDefault, nil
	}
	if limit < 1 || limit > reportPageMaximum {
		return 0, reportProtocolError("invalid_limit", "Billing report page size must be between 1 and 100.")
	}
	return limit, nil
}

func decodeReportCursor(raw string, report seam.BillingReport) (int, error) {
	if raw == "" || len(raw) > maxReportCursor {
		return 0, reportProtocolError("invalid_cursor", "The billing report cursor is invalid.")
	}
	decoded, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return 0, reportProtocolError("invalid_cursor", "The billing report cursor is invalid.")
	}
	decoder := json.NewDecoder(bytes.NewReader(decoded))
	decoder.DisallowUnknownFields()
	var cursor reportCursor
	if err = decoder.Decode(&cursor); err != nil {
		return 0, reportProtocolError("invalid_cursor", "The billing report cursor is invalid.")
	}
	var extra any
	if err = decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return 0, reportProtocolError("invalid_cursor", "The billing report cursor is invalid.")
	}
	canonical, err := json.Marshal(cursor)
	if err != nil || !bytes.Equal(decoded, canonical) || cursor.Version != 1 || cursor.ReportID != string(report.ID) ||
		cursor.SourceDigest != report.SourceDigest || cursor.RowCount != report.RowCount ||
		cursor.NextOrdinal <= 0 || cursor.NextOrdinal >= report.RowCount {
		return 0, reportProtocolError("cursor_mismatch", "The billing report cursor does not match this retained report.")
	}
	return cursor.NextOrdinal, nil
}

func encodeReportCursor(report seam.BillingReport, next int) string {
	cursor := reportCursor{Version: 1, ReportID: string(report.ID), SourceDigest: report.SourceDigest,
		RowCount: report.RowCount, NextOrdinal: next}
	encoded, _ := json.Marshal(cursor)
	return base64.RawURLEncoding.EncodeToString(encoded)
}
