package subscriptioncomparison

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type historyCursor struct {
	AccountID  seam.OpaqueID `json:"a"`
	VendorID   string        `json:"v"`
	StartNS    int64         `json:"s"`
	EndNS      int64         `json:"e"`
	RecordedNS int64         `json:"r"`
	EvidenceID seam.OpaqueID `json:"i"`
}

func (s *Store) ReadChargeHistory(ctx context.Context, request seam.SubscriptionChargeHistoryRequest) (seam.SubscriptionChargeHistoryReply, error) {
	if err := s.ready(); err != nil {
		return seam.SubscriptionChargeHistoryReply{}, err
	}
	if !validScope(request.SubscriptionPeriodScope) || request.Limit < 1 || request.Limit > 100 || len(request.Cursor) > 2048 {
		return seam.SubscriptionChargeHistoryReply{}, errors.New("subscription comparison: invalid charge history scope or page size")
	}
	var cursor *historyCursor
	if request.Cursor != "" {
		decoded, err := decodeCursor(request.Cursor)
		if err != nil || decoded.AccountID != request.AccountID || decoded.VendorID != request.VendorID ||
			decoded.StartNS != request.PeriodStart.UnixNano() || decoded.EndNS != request.PeriodEnd.UnixNano() || decoded.EvidenceID == "" {
			return seam.SubscriptionChargeHistoryReply{}, errors.New("subscription comparison: history cursor is invalid for the requested scope")
		}
		cursor = &decoded
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return seam.SubscriptionChargeHistoryReply{}, err
	}
	defer tx.Close()
	query := `SELECT evidence_json,recorded_ns,evidence_id FROM subscription_charge_evidence
		WHERE account_id=? AND vendor_id=? AND period_start_ns=? AND period_end_ns=?`
	args := []any{request.AccountID, request.VendorID, request.PeriodStart.UnixNano(), request.PeriodEnd.UnixNano()}
	if cursor != nil {
		query += ` AND (recorded_ns<? OR (recorded_ns=? AND evidence_id<?))`
		args = append(args, cursor.RecordedNS, cursor.RecordedNS, cursor.EvidenceID)
	}
	query += ` ORDER BY recorded_ns DESC,evidence_id DESC LIMIT ?`
	args = append(args, request.Limit+1)
	rows, err := tx.Query(ctx, query, args...)
	if err != nil {
		return seam.SubscriptionChargeHistoryReply{}, err
	}
	defer rows.Close()
	out := seam.SubscriptionChargeHistoryReply{SubscriptionPeriodScope: request.SubscriptionPeriodScope,
		Evidence: make([]seam.SubscriptionChargeEvidence, 0, request.Limit)}
	var more *historyCursor
	for rows.Next() {
		var raw, id string
		var recordedNS int64
		if err = rows.Scan(&raw, &recordedNS, &id); err != nil {
			return seam.SubscriptionChargeHistoryReply{}, err
		}
		if len(out.Evidence) == request.Limit {
			more = &historyCursor{AccountID: request.AccountID, VendorID: request.VendorID,
				StartNS: request.PeriodStart.UnixNano(), EndNS: request.PeriodEnd.UnixNano(),
				RecordedNS: out.Evidence[len(out.Evidence)-1].RecordedAt.UnixNano(), EvidenceID: out.Evidence[len(out.Evidence)-1].EvidenceID}
			break
		}
		var item seam.SubscriptionChargeEvidence
		if err = json.Unmarshal([]byte(raw), &item); err != nil {
			return seam.SubscriptionChargeHistoryReply{}, errors.New("subscription comparison: retained charge history is malformed")
		}
		if string(item.EvidenceID) != id || item.RecordedAt.UnixNano() != recordedNS {
			return seam.SubscriptionChargeHistoryReply{}, errors.New("subscription comparison: charge history index disagrees with evidence")
		}
		out.Evidence = append(out.Evidence, item)
	}
	if err = rows.Err(); err != nil {
		return seam.SubscriptionChargeHistoryReply{}, err
	}
	if more != nil {
		out.NextCursor, err = encodeCursor(*more)
	}
	return out, err
}

func encodeCursor(cursor historyCursor) (string, error) {
	raw, err := json.Marshal(cursor)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func decodeCursor(value string) (historyCursor, error) {
	var cursor historyCursor
	raw, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return cursor, err
	}
	if len(raw) > 1024 {
		return cursor, fmt.Errorf("cursor too large")
	}
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&cursor); err != nil {
		return cursor, err
	}
	if err = decoder.Decode(&struct{}{}); err != io.EOF {
		return cursor, errors.New("invalid cursor encoding")
	}
	if cursor.RecordedNS <= 0 || cursor.StartNS >= cursor.EndNS {
		return cursor, errors.New("invalid cursor bounds")
	}
	return cursor, nil
}
