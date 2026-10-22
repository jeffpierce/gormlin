package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func init() {
	ledger.Register(ledger.Migration{Version: 5, Name: "completed-provider-preview", SQL: []string{
		`CREATE TABLE provider_recovery_previews (
		 snapshot_id TEXT PRIMARY KEY, operation_id TEXT NOT NULL REFERENCES provider_attempts(operation_id),
		 conversation_id TEXT NOT NULL, head_id TEXT NOT NULL, generation INTEGER NOT NULL,
		 observation_id TEXT NOT NULL REFERENCES provider_recovery_events(event_id),
		 digest TEXT NOT NULL, payload_json TEXT NOT NULL)`,
	}})
}

func (s *Store) SaveRecoveryPreview(ctx context.Context, snapshot seam.RecoveryPreviewSnapshot) error {
	raw, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec(ctx, `INSERT INTO provider_recovery_previews(snapshot_id,operation_id,conversation_id,head_id,generation,observation_id,digest,payload_json) VALUES(?,?,?,?,?,?,?,?)`,
		string(snapshot.SnapshotID), string(snapshot.AttemptOperationID), string(snapshot.ConversationID), string(snapshot.HeadID), snapshot.Generation, string(snapshot.ObservationID), snapshot.Digest, string(raw))
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) LoadRecoveryPreview(ctx context.Context, snapshotID seam.OpaqueID) (seam.RecoveryPreviewSnapshot, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return seam.RecoveryPreviewSnapshot{}, err
	}
	defer tx.Close()
	var raw string
	if err := tx.QueryRow(ctx, `SELECT payload_json FROM provider_recovery_previews WHERE snapshot_id=?`, string(snapshotID)).Scan(&raw); err != nil {
		return seam.RecoveryPreviewSnapshot{}, err
	}
	var snapshot seam.RecoveryPreviewSnapshot
	err = json.Unmarshal([]byte(raw), &snapshot)
	return snapshot, err
}

func (s *Store) LoadRecoveryAdoption(ctx context.Context, commandID seam.OpaqueID) (*seam.SavedRecoveryAdoption, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Close()
	var kind, raw, evidence string
	err = tx.QueryRow(ctx, `SELECT event_kind,result_json,observation_json FROM provider_recovery_events WHERE action_command_id=?`, string(commandID)).Scan(&kind, &raw, &evidence)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if kind != "adopt_completed" {
		return nil, fmt.Errorf("recovery command identity belongs to another action")
	}
	var saved seam.SavedRecoveryAdoption
	if err := json.Unmarshal([]byte(raw), &saved.Reply); err != nil {
		return nil, err
	}
	var metadata struct {
		Request seam.RecoveryAdoptRequest `json:"request"`
	}
	if err := json.Unmarshal([]byte(evidence), &metadata); err != nil {
		return nil, err
	}
	if metadata.Request.CommandID != commandID {
		return nil, errors.New("adoption action request evidence unavailable")
	}
	saved.Request = metadata.Request
	return &saved, nil
}
