package dag

import (
	"context"
	"path/filepath"
	"strconv"

	"github.com/jeffpierce/gormlin/internal/conversation"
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

func (s *Store) createWorkspace(ctx context.Context, cmd seam.DAGCreateCommand, prepared *seam.DAGRunWorkspace) (*seam.DAGRunWorkspace, error) {
	if cmd.Agent != nil {
		caller, err := s.conversations.ReadAcceptedToolCallerTx(ctx, nil, cmd.Agent.Actor)
		if err != nil || caller.Workspace == nil {
			return nil, err
		}
		// Preserve the accepted path/source/revision even after General or the
		// parent selector changed. Do not re-resolve or filesystem-check it here.
		prepared = &seam.DAGRunWorkspace{Selection: *caller.Workspace, ConfigRevision: caller.ConfigRevision}
	} else if prepared != nil {
		if err := s.conversations.ValidateWorkspaceSelectionTx(ctx, nil, prepared.Selection); err != nil {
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

// inheritTaskWorkspace gives a freshly admitted child the run's workspace.
func (s *Store) inheritTaskWorkspace(ctx context.Context, producer *conversation.WorkProducer, run *runDoc, originID seam.OpaqueID) error {
	value := run.Workspace
	if value == nil {
		return nil
	}
	if value.Selection.Path == "" {
		s.log.Warn("Jobs workspace inheritance unavailable", "module", "dag", "run_id", run.RunID,
			"work_origin_id", originID, "cause", "accepted_workspace_path_not_recorded")
		return nil
	}
	return s.conversations.InheritChildWorkspaceTx(ctx, nil, producer, originID, value.Selection)
}
