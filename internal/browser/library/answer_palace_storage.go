package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func sameAnswerIdentity(a, b seam.BrowserAnswerPalaceSave) bool {
	return a.AnswerID == b.AnswerID && a.Source == b.Source && a.SourceKey == b.SourceKey && a.PayloadDigest == b.PayloadDigest
}

func validateAnswerPalace(candidate seam.BrowserAnswerPalaceSave, settling bool) error {
	if candidate.AnswerID == "" || candidate.Source.PrincipalID == "" || candidate.Source.ConversationID == "" || candidate.Source.OperationID == "" || candidate.Source.MessageID == "" || candidate.Database == "" {
		return fmt.Errorf("browser answer palace: incomplete immutable identity")
	}
	if len(candidate.AnswerID) > 256 || len(candidate.Database) > 256 || len(candidate.ErrorCode) > 256 || len(candidate.Error) > 4096 {
		return fmt.Errorf("browser answer palace: identity or failure metadata is too large")
	}
	if !lowerHex(candidate.SourceKey, 64) || !lowerHex(candidate.PayloadDigest, 64) {
		return fmt.Errorf("browser answer palace: source or payload digest is invalid")
	}
	if settling {
		switch candidate.State {
		case answerPalaceStatePending:
			if candidate.Receipt != nil {
				return fmt.Errorf("browser answer palace: pending settlement cannot carry a saved receipt")
			}
		case answerPalaceStateSaved:
			if err := validateReceipt(candidate); err != nil {
				return err
			}
		case answerPalaceStateFailed, answerPalaceStateUnavailable:
			if candidate.Receipt != nil {
				return fmt.Errorf("browser answer palace: failed settlement cannot carry a saved receipt")
			}
			if candidate.ErrorCode == "" && candidate.Error == "" {
				return fmt.Errorf("browser answer palace: failed settlement needs a bounded cause")
			}
		default:
			return fmt.Errorf("browser answer palace: invalid settlement state %q", candidate.State)
		}
	} else if candidate.State != answerPalaceStateUnsaved && candidate.State != answerPalaceStatePending && candidate.State != answerPalaceStateSaved && candidate.State != answerPalaceStateFailed && candidate.State != answerPalaceStateUnavailable {
		return fmt.Errorf("browser answer palace: invalid retained state %q", candidate.State)
	}
	return nil
}

func validateReceipt(candidate seam.BrowserAnswerPalaceSave) error {
	r := candidate.Receipt
	if r == nil || r.SourceKey != candidate.SourceKey || r.PayloadDigest != candidate.PayloadDigest || r.Database != candidate.Database || r.MemoryID <= 0 || r.ReceiptID == "" || len(r.ReceiptID) > 256 || r.SavedAt == "" || r.VerifiedAt == "" {
		return fmt.Errorf("browser answer palace: saved settlement lacks a coherent Palace receipt")
	}
	savedAt, err := time.Parse(time.RFC3339Nano, r.SavedAt)
	if err != nil || savedAt.IsZero() {
		return fmt.Errorf("browser answer palace: receipt saved_at is invalid")
	}
	verifiedAt, err := time.Parse(time.RFC3339Nano, r.VerifiedAt)
	if err != nil || verifiedAt.IsZero() || verifiedAt.Before(savedAt) {
		return fmt.Errorf("browser answer palace: receipt verified_at is invalid")
	}
	return nil
}

func lowerHex(value string, length int) bool {
	if len(value) != length {
		return false
	}
	return strings.Trim(value, "0123456789abcdef") == ""
}

func loadAnswerPalaceRow(ctx context.Context, tx interface {
	QueryRow(context.Context, string, ...any) *sql.Row
}, answerID, principalID string) (*answerPalaceRow, error) {
	var row answerPalaceRow
	var source seam.RetainedAnswerSource
	err := tx.QueryRow(ctx, `SELECT answer_id,principal_id,conversation_id,operation_id,message_id,source_key,payload_digest,database_name,state,error_code,error_text,receipt_json
		FROM browser_library_answer_palace WHERE answer_id=? AND principal_id=?`, answerID, principalID).
		Scan(&row.save.AnswerID, &source.PrincipalID, &source.ConversationID, &source.OperationID, &source.MessageID, &row.save.SourceKey, &row.save.PayloadDigest, &row.save.Database, &row.save.State, &row.save.ErrorCode, &row.save.Error, &row.receiptJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	row.save.Source = source
	if row.receiptJSON != "" {
		var receipt seam.PalaceAnswerReceipt
		if err := json.Unmarshal([]byte(row.receiptJSON), &receipt); err != nil {
			return nil, fmt.Errorf("browser answer palace: invalid retained receipt")
		}
		row.save.Receipt = &receipt
	}
	if err := validateAnswerPalace(row.save, false); err != nil {
		return nil, err
	}
	if row.save.State != answerPalaceStateSaved && row.save.Receipt != nil {
		return nil, fmt.Errorf("browser answer palace: non-saved row carries a saved receipt")
	}
	if row.save.State == answerPalaceStateSaved {
		if err := validateReceipt(row.save); err != nil {
			return nil, err
		}
	}
	return &row, nil
}

func sameSavedProof(a, b seam.BrowserAnswerPalaceSave) bool {
	if a.Receipt == nil || b.Receipt == nil {
		return false
	}
	return a.Receipt.SourceKey == b.Receipt.SourceKey && a.Receipt.PayloadDigest == b.Receipt.PayloadDigest && a.Receipt.Database == b.Receipt.Database && a.Receipt.MemoryID == b.Receipt.MemoryID && a.Receipt.ReceiptID == b.Receipt.ReceiptID && a.Receipt.SavedAt == b.Receipt.SavedAt
}

func findAnswerPalaceSource(ctx context.Context, tx interface {
	QueryRow(context.Context, string, ...any) *sql.Row
}, sourceKey string) (string, error) {
	var answerID string
	err := tx.QueryRow(ctx, `SELECT answer_id FROM browser_library_answer_palace WHERE source_key=?`, sourceKey).Scan(&answerID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return answerID, err
}

func insertAnswerPalace(ctx context.Context, tx interface {
	Exec(context.Context, string, ...any) (sql.Result, error)
}, candidate seam.BrowserAnswerPalaceSave, now time.Time) error {
	receipt, err := receiptJSON(candidate)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO browser_library_answer_palace(answer_id,principal_id,conversation_id,operation_id,message_id,source_key,payload_digest,database_name,state,error_code,error_text,receipt_json,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, candidate.AnswerID, candidate.Source.PrincipalID, candidate.Source.ConversationID, candidate.Source.OperationID, candidate.Source.MessageID, candidate.SourceKey, candidate.PayloadDigest, candidate.Database, candidate.State, candidate.ErrorCode, candidate.Error, receipt, now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano))
	return err
}

func updateAnswerPalace(ctx context.Context, tx interface {
	Exec(context.Context, string, ...any) (sql.Result, error)
}, candidate seam.BrowserAnswerPalaceSave, now time.Time) error {
	receipt, err := receiptJSON(candidate)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE browser_library_answer_palace SET state=?,error_code=?,error_text=?,receipt_json=?,updated_at=? WHERE answer_id=? AND principal_id=?`, candidate.State, candidate.ErrorCode, candidate.Error, receipt, now.Format(time.RFC3339Nano), candidate.AnswerID, candidate.Source.PrincipalID)
	return err
}

func receiptJSON(candidate seam.BrowserAnswerPalaceSave) (string, error) {
	if candidate.Receipt == nil {
		return "", nil
	}
	b, err := json.Marshal(candidate.Receipt)
	if err != nil {
		return "", fmt.Errorf("browser answer palace: encode receipt: %w", err)
	}
	if len(b) > 8192 {
		return "", fmt.Errorf("browser answer palace: receipt is too large")
	}
	return string(b), nil
}
