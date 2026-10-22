package dag

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strconv"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type WorkspaceResolver func(context.Context, seam.OpaqueID) (seam.ConfigRevision, seam.AcceptedWorkspace, error)

func (s *Store) prepareGUIWorkspace(ctx context.Context, cmd seam.DAGCreateCommand) (*seam.DAGRunWorkspace, error) {
	if cmd.Agent != nil || s.resolveWorkspace == nil {
		return nil, nil // Historical/isolated hosts may have no workspace authority.
	}
	revision, selected, err := s.resolveWorkspace(ctx, cmd.ConversationID)
	if err != nil {
		return nil, err
	}
	if revision.String() != strconv.FormatUint(cmd.ExpectedConfigRevision, 10) {
		return nil, typed(seam.CodeConfigStale, seam.PhaseValidation, "workspace_config_changed", "Workspace configuration changed before job creation.")
	}
	return &seam.DAGRunWorkspace{Selection: selected, ConfigRevision: revision}, nil
}

func (s *Store) createWorkspaceTx(ctx context.Context, tx *ledger.WriteTx, cmd seam.DAGCreateCommand, prepared *seam.DAGRunWorkspace) (*seam.DAGRunWorkspace, error) {
	if cmd.Agent != nil {
		caller, err := s.conversations.ReadAcceptedToolCallerTx(ctx, tx, cmd.Agent.Actor)
		if err != nil || caller.Workspace == nil {
			return nil, err
		}
		// Preserve the accepted path/source/revision even after General or the
		// parent selector changed. Do not re-resolve or filesystem-check it here.
		prepared = &seam.DAGRunWorkspace{Selection: *caller.Workspace, ConfigRevision: caller.ConfigRevision}
	} else if prepared != nil {
		if err := s.conversations.ValidateWorkspaceSelectionTx(ctx, tx, prepared.Selection); err != nil {
			return nil, err
		}
	}
	if prepared != nil {
		if err := validateRunWorkspace(*prepared, cmd.ConversationID); err != nil {
			return nil, err
		}
	}
	return prepared, nil
}

func validateRunWorkspace(value seam.DAGRunWorkspace, parent seam.OpaqueID) error {
	selection := value.Selection
	if selection.ConversationID != parent || selection.Revision < 0 || value.ConfigRevision.IsZero() ||
		(selection.Source != "operation" && selection.Source != "conversation" && selection.Source != "general" && selection.Source != "boot") ||
		(selection.Path != "" && !filepath.IsAbs(selection.Path)) {
		return invalid("workspace_snapshot", "The retained job workspace snapshot is inconsistent.")
	}
	return nil
}

func (s *Store) retainRunWorkspaceTx(ctx context.Context, tx *ledger.WriteTx, runID seam.OpaqueID, value *seam.DAGRunWorkspace) error {
	if value == nil {
		return nil
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "UPDATE dag_runs SET workspace_json=? WHERE run_id=?", string(raw), runID)
	if err == nil {
		s.log.Info("Jobs workspace captured", "module", "conversation", "component", "dag", "run_id", runID,
			"workspace_path", value.Selection.Path, "workspace_source", value.Selection.Source,
			"workspace_revision", value.Selection.Revision, "workspace_config_revision", value.ConfigRevision)
	}
	return err
}

func (s *Store) readRunWorkspace(ctx context.Context, q queryer, runID seam.OpaqueID) (*seam.DAGRunWorkspace, error) {
	var raw sql.NullString
	var parent seam.OpaqueID
	if err := q.QueryRow(ctx, "SELECT workspace_json,parent_conversation_id FROM dag_runs WHERE run_id=?", runID).Scan(&raw, &parent); err != nil {
		return nil, err
	}
	if !raw.Valid {
		return nil, nil
	}
	var value seam.DAGRunWorkspace
	if len(raw.String) > 256<<10 || json.Unmarshal([]byte(raw.String), &value) != nil {
		return nil, invalid("workspace_snapshot", "The retained job workspace snapshot is invalid.")
	}
	if err := validateRunWorkspace(value, parent); err != nil {
		return nil, err
	}
	return &value, nil
}

func (s *Store) inheritTaskWorkspaceTx(ctx context.Context, tx *ledger.WriteTx, producer *conversation.WorkProducer, runID, originID seam.OpaqueID) error {
	value, err := s.readRunWorkspace(ctx, tx, runID)
	if err != nil || value == nil {
		return err
	}
	if value.Selection.Path == "" {
		s.log.Warn("Jobs workspace inheritance unavailable", "module", "conversation", "component", "dag", "run_id", runID,
			"work_origin_id", originID, "cause", "accepted_workspace_path_not_recorded")
		return nil
	}
	return s.conversations.InheritChildWorkspaceTx(ctx, tx, producer, originID, value.Selection)
}
