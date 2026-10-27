package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) SaveRecoveryPreview(_ context.Context, snapshot seam.RecoveryPreviewSnapshot) error {
	f := s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.previews[snapshot.SnapshotID] = snapshot
	s.log.Info("conversation.recovery.preview_saved", "module", "conversation", "snapshot_id", snapshot.SnapshotID, "operation_id", snapshot.AttemptOperationID)
	return nil
}

func (s *Store) LoadRecoveryPreview(_ context.Context, snapshotID seam.OpaqueID) (seam.RecoveryPreviewSnapshot, error) {
	f := s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	snapshot, ok := f.previews[snapshotID]
	if !ok {
		return seam.RecoveryPreviewSnapshot{}, conversationMissing("recovery_preview_missing")
	}
	return snapshot, nil
}

func (s *Store) LoadRecoveryAdoption(_ context.Context, commandID seam.OpaqueID) (*seam.SavedRecoveryAdoption, error) {
	f := s.flight()
	f.mu.Lock()
	event := f.eventByCommand(commandID)
	var saved recoveryEvent
	if event != nil {
		saved = *event
	}
	f.mu.Unlock()
	if event == nil {
		return nil, nil
	}
	if saved.Kind != "adopt_completed" {
		return nil, fmt.Errorf("recovery command identity belongs to another action")
	}
	var out seam.SavedRecoveryAdoption
	if err := json.Unmarshal([]byte(saved.Result), &out.Reply); err != nil {
		return nil, err
	}
	var metadata struct {
		Request seam.RecoveryAdoptRequest `json:"request"`
	}
	if err := json.Unmarshal([]byte(saved.Observation), &metadata); err != nil {
		return nil, err
	}
	if metadata.Request.CommandID != commandID {
		return nil, errors.New("adoption action request evidence unavailable")
	}
	out.Request = metadata.Request
	return &out, nil
}
