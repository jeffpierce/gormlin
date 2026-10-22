package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	answerPalaceStateUnsaved     = "unsaved"
	answerPalaceStatePending     = "pending"
	answerPalaceStateSaved       = "saved"
	answerPalaceStateFailed      = "failed"
	answerPalaceStateUnavailable = "unavailable"
)

type answerPalaceError struct {
	Stage string
	Cause error
}

func (e *answerPalaceError) Error() string {
	return fmt.Sprintf("browser answer palace %s: %v", e.Stage, e.Cause)
}
func (e *answerPalaceError) Unwrap() error { return e.Cause }

func answerPalaceErr(stage string, err error) error {
	if err == nil {
		return nil
	}
	return &answerPalaceError{Stage: stage, Cause: err}
}

type answerPalaceRow struct {
	save        seam.BrowserAnswerPalaceSave
	receiptJSON string
}

// LoadAnswerPalace returns nil,nil when no intent exists for this principal.
// It never reads or reconstructs the answer body.
func (s *Store) LoadAnswerPalace(ctx context.Context, principalID, answerID string) (*seam.BrowserAnswerPalaceSave, error) {
	if principalID == "" || answerID == "" {
		return nil, fmt.Errorf("browser answer palace: principal and answer are required")
	}
	if s == nil || s.ledger == nil {
		return nil, fmt.Errorf("browser answer palace: store unavailable")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, answerPalaceErr("read.begin", err)
	}
	defer tx.Close()
	row, err := loadAnswerPalaceRow(ctx, tx, answerID, principalID)
	if err != nil {
		return nil, answerPalaceErr("read.row", err)
	}
	if row == nil {
		return nil, nil
	}
	return &row.save, nil
}

// PrepareAnswerPalace durably records the pending destination before any
// Palace call. Existing identity keeps its original destination.
func (s *Store) PrepareAnswerPalace(ctx context.Context, candidate seam.BrowserAnswerPalaceSave) (seam.BrowserAnswerPalaceSave, error) {
	if err := validateAnswerPalace(candidate, false); err != nil {
		return seam.BrowserAnswerPalaceSave{}, err
	}
	if s == nil || s.ledger == nil {
		return seam.BrowserAnswerPalaceSave{}, fmt.Errorf("browser answer palace: store unavailable")
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return seam.BrowserAnswerPalaceSave{}, answerPalaceErr("prepare.begin", err)
	}
	defer tx.Rollback()
	existing, err := loadAnswerPalaceRow(ctx, tx, candidate.AnswerID, candidate.Source.PrincipalID)
	if err != nil {
		return seam.BrowserAnswerPalaceSave{}, answerPalaceErr("prepare.read", err)
	}
	if existing != nil {
		if !sameAnswerIdentity(existing.save, candidate) {
			return seam.BrowserAnswerPalaceSave{}, fmt.Errorf("browser answer palace: answer identity conflict")
		}
		if existing.save.State == answerPalaceStateSaved {
			return existing.save, nil
		}
		candidate = existing.save
		candidate.State = answerPalaceStatePending
		candidate.ErrorCode, candidate.Error, candidate.Receipt = "", "", nil
		if err := updateAnswerPalace(ctx, tx, candidate, time.Now().UTC()); err != nil {
			return seam.BrowserAnswerPalaceSave{}, answerPalaceErr("prepare.update", err)
		}
	} else {
		claimedBy, err := findAnswerPalaceSource(ctx, tx, candidate.SourceKey)
		if err != nil {
			return seam.BrowserAnswerPalaceSave{}, answerPalaceErr("prepare.source", err)
		}
		if claimedBy != "" {
			return seam.BrowserAnswerPalaceSave{}, fmt.Errorf("browser answer palace: source identity already belongs to answer %q", claimedBy)
		}
		candidate.State = answerPalaceStatePending
		candidate.ErrorCode, candidate.Error, candidate.Receipt = "", "", nil
		if err := insertAnswerPalace(ctx, tx, candidate, time.Now().UTC()); err != nil {
			return seam.BrowserAnswerPalaceSave{}, answerPalaceErr("prepare.insert", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return seam.BrowserAnswerPalaceSave{}, answerPalaceErr("prepare.commit", err)
	}
	return candidate, nil
}

// SettleAnswerPalace stores only the observed Palace metadata. A saved row is
// monotonic against late failed or uncertain replies.
func (s *Store) SettleAnswerPalace(ctx context.Context, candidate seam.BrowserAnswerPalaceSave) (seam.BrowserAnswerPalaceSave, error) {
	if err := validateAnswerPalace(candidate, true); err != nil {
		return seam.BrowserAnswerPalaceSave{}, err
	}
	if s == nil || s.ledger == nil {
		return seam.BrowserAnswerPalaceSave{}, fmt.Errorf("browser answer palace: store unavailable")
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return seam.BrowserAnswerPalaceSave{}, answerPalaceErr("settle.begin", err)
	}
	defer tx.Rollback()
	existing, err := loadAnswerPalaceRow(ctx, tx, candidate.AnswerID, candidate.Source.PrincipalID)
	if err != nil {
		return seam.BrowserAnswerPalaceSave{}, answerPalaceErr("settle.read", err)
	}
	if existing == nil {
		return seam.BrowserAnswerPalaceSave{}, fmt.Errorf("browser answer palace: pending intent is missing")
	}
	if !sameAnswerIdentity(existing.save, candidate) || existing.save.Database != candidate.Database {
		return seam.BrowserAnswerPalaceSave{}, fmt.Errorf("browser answer palace: immutable intent conflict")
	}
	if existing.save.State == answerPalaceStateSaved {
		if candidate.State != answerPalaceStateSaved {
			return existing.save, nil
		}
		if !sameSavedProof(existing.save, candidate) {
			return seam.BrowserAnswerPalaceSave{}, fmt.Errorf("browser answer palace: conflicting saved Palace receipt")
		}
		return candidate, nil
	}
	if err := updateAnswerPalace(ctx, tx, candidate, time.Now().UTC()); err != nil {
		return seam.BrowserAnswerPalaceSave{}, answerPalaceErr("settle.update", err)
	}
	if err := tx.Commit(); err != nil {
		return seam.BrowserAnswerPalaceSave{}, answerPalaceErr("settle.commit", err)
	}
	return candidate, nil
}

// LoadAnswerReference resolves the durable Browser-owned answer attachment and
// applies the monotonic close fence. The caller must still validate the exact
// retained conversation operation/message before reading its content.
func (s *Store) LoadAnswerReference(ctx context.Context, answerID string) (*seam.BrowserAnswerReference, error) {
	if answerID == "" {
		return nil, fmt.Errorf("browser library: answer id is required")
	}
	if s == nil || s.ledger == nil {
		return nil, fmt.Errorf("browser library: store unavailable")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Close()
	return LoadAnswerReferenceTx(ctx, tx, answerID)
}

// LoadAnswerReferenceTx resolves an answer reference in a caller-owned
// snapshot. Forward admission uses this form so the source, route and send
// link share one transaction.
func LoadAnswerReferenceTx(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) *sql.Row
}, answerID string) (*seam.BrowserAnswerReference, error) {
	if answerID == "" {
		return nil, fmt.Errorf("browser library: answer id is required")
	}
	var answer seam.BrowserAnswerReference
	var created, updated string
	err := q.QueryRow(ctx, `SELECT answer_id,tab_id,conversation_id,request_id,operation_id,observed_url,state,created_at,updated_at
		FROM browser_library_answers WHERE answer_id=? AND NOT EXISTS
		(SELECT 1 FROM browser_library_answer_closes WHERE answer_id=?)`, answerID, answerID).
		Scan(&answer.ID, &answer.TabID, &answer.ConversationID, &answer.RequestID, &answer.OperationID, &answer.ObservedURL, &answer.State, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	answer.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
	if err != nil {
		return nil, fmt.Errorf("browser library: answer created_at: %w", err)
	}
	answer.UpdatedAt, err = time.Parse(time.RFC3339Nano, updated)
	if err != nil {
		return nil, fmt.Errorf("browser library: answer updated_at: %w", err)
	}
	return &answer, nil
}
