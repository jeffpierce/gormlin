package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/workspace"
)

// fenceAcceptedWorkspaceTx makes the selector read used by message admission
// part of the same writer transaction as the dispatch reservation. A zero
// revision is meaningful: it is the inherited/unset selector state.
func fenceAcceptedWorkspaceTx(ctx context.Context, tx *ledger.WriteTx, cmd seam.SendCommand, accepted seam.Accepted) error {
	if accepted.Workspace == nil {
		return nil // historical accepted frames predate workspace capture.
	}
	if accepted.Workspace.ConversationID != cmd.ConversationID {
		return journalError(seam.CodeProtocolUnqualified, "workspace_coordinate_mismatch", "The accepted workspace does not name this conversation.")
	}
	if accepted.Workspace.Source == "operation" {
		return nil
	}
	current, err := readWorkspaceTx(ctx, tx, cmd.ConversationID)
	if err != nil {
		return err
	}
	if current.Revision != accepted.Workspace.Revision {
		return journalError(seam.CodeCatalogStale, "workspace_revision_changed", "The conversation workspace changed before durable admission.")
	}
	return nil
}

func readWorkspaceTx(ctx context.Context, q catalogReader, id seam.OpaqueID) (seam.ConversationWorkspace, error) {
	out := seam.ConversationWorkspace{ConversationID: id}
	err := q.QueryRow(ctx, `SELECT workspace_revision,path FROM conversation_workspaces WHERE conversation_id=?`, string(id)).Scan(&out.Revision, &out.Path)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	return out, err
}

func (s *Store) ReadConversationWorkspace(ctx context.Context, id seam.OpaqueID) (seam.ConversationWorkspace, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return seam.ConversationWorkspace{}, err
	}
	defer tx.Close()
	return readWorkspaceTx(ctx, tx, id)
}

func validateWorkspacePath(path string) error {
	if path == "" {
		return nil
	}
	if !utf8.ValidString(path) || utf8.RuneCountInString(path) > 32767 {
		return catalogError(seam.CodeConfigInvalid, "workspace_path_invalid", "The selected workspace path is too long or invalid text.")
	}
	if err := workspace.ValidatePath(path); err != nil {
		return catalogError(seam.CodeConfigInvalid, "workspace_path_unavailable", "The selected workspace directory is unavailable.")
	}
	return nil
}

// replayWorkspaceAction preserves catalogAction's exact-command replay when a
// later retry's path has disappeared. This read is only a fast path; a race
// with a first writer is still resolved by catalogAction's writer transaction.
func (s *Store) replayWorkspaceAction(ctx context.Context, cmd seam.SetConversationWorkspaceCommand) (seam.ConversationMutation, bool, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return seam.ConversationMutation{}, false, err
	}
	defer tx.Close()
	if err := requireEndpointTx(ctx, tx, cmd.Endpoint); err != nil {
		return seam.ConversationMutation{}, false, err
	}
	var savedDigest, savedJSON, savedAction, savedEndpointID, savedConversationID string
	err = tx.QueryRow(ctx, `SELECT request_digest,result_json,action,endpoint_id,conversation_id FROM conversation_actions WHERE command_id=?`, string(cmd.CommandID)).
		Scan(&savedDigest, &savedJSON, &savedAction, &savedEndpointID, &savedConversationID)
	if errors.Is(err, sql.ErrNoRows) {
		return seam.ConversationMutation{}, false, nil
	}
	if err != nil {
		return seam.ConversationMutation{}, false, err
	}
	var original seam.SurfaceEndpoint
	var closed bool
	err = tx.QueryRow(ctx, `SELECT endpoint_id,endpoint_generation,principal_id,host_id,closed FROM surface_endpoints WHERE endpoint_id=?`, savedEndpointID).
		Scan(&original.EndpointID, &original.Generation, &original.PrincipalID, &original.HostID, &closed)
	if err != nil {
		return seam.ConversationMutation{}, false, err
	}
	if original.PrincipalID == "" || original.PrincipalID != cmd.Endpoint.PrincipalID {
		return seam.ConversationMutation{}, false, catalogError(seam.CodeConversationActionConflict, "action_principal_mismatch", "This saved workspace receipt belongs to a different principal.")
	}
	digest, err := actionDigest("workspace-set", seam.CatalogActionOwner{CommandID: cmd.CommandID, Endpoint: original}, cmd)
	if err != nil {
		return seam.ConversationMutation{}, false, err
	}
	if savedAction != "workspace-set" || savedDigest != digest || savedConversationID != string(cmd.ConversationID) {
		return seam.ConversationMutation{}, false, catalogError(seam.CodeConversationActionConflict, "command_changed", "This command identity already records a different conversation action.")
	}
	var result seam.ConversationMutation
	if err := json.Unmarshal([]byte(savedJSON), &result); err != nil {
		return seam.ConversationMutation{}, false, err
	}
	if result.CommandID != cmd.CommandID || result.Action != "workspace-set" || result.Attachment == nil ||
		result.Attachment.AttachmentID != cmd.AttachmentID || result.Attachment.Revision != cmd.ExpectedAttachmentRevision ||
		result.Attachment.ConversationID != cmd.ConversationID || result.Attachment.EndpointID != original.EndpointID ||
		result.Attachment.EndpointGeneration != original.Generation || result.Workspace == nil ||
		result.Workspace.ConversationID != cmd.ConversationID || result.Workspace.Revision <= cmd.ExpectedWorkspaceRevision ||
		result.Workspace.Path != cmd.Path {
		return seam.ConversationMutation{}, false, catalogError(seam.CodeConversationActionConflict, "command_changed", "This command identity already records a different conversation action.")
	}
	return result, true, nil
}

func (s *Store) SetConversationWorkspace(ctx context.Context, cmd seam.SetConversationWorkspaceCommand) (seam.ConversationMutation, error) {
	if replay, found, err := s.replayWorkspaceAction(ctx, cmd); err != nil || found {
		return replay, err
	}
	if cmd.Path != "" {
		if err := validateWorkspacePath(cmd.Path); err != nil {
			return seam.ConversationMutation{}, err
		}
	}
	return s.catalogAction(ctx, "workspace-set", cmd.CatalogActionOwner, cmd, func(ctx context.Context, tx *ledger.WriteTx, r *seam.ConversationMutation) error {
		a, err := validateAttachmentTx(ctx, tx, seam.AttachmentCoordinate{Endpoint: cmd.Endpoint, AttachmentID: cmd.AttachmentID, AttachmentRevision: cmd.ExpectedAttachmentRevision, ConversationID: cmd.ConversationID})
		if err != nil {
			return err
		}
		c, err := coordinateTx(ctx, tx, cmd.ConversationID)
		if err != nil {
			return err
		}
		current, err := readWorkspaceTx(ctx, tx, cmd.ConversationID)
		if err != nil {
			return err
		}
		if current.Revision != cmd.ExpectedWorkspaceRevision {
			return catalogError(seam.CodeCatalogStale, "workspace_revision_mismatch", "The conversation workspace changed; refresh it before retrying.")
		}
		next := current.Revision + 1
		_, err = tx.Exec(ctx, `INSERT INTO conversation_workspaces(conversation_id,workspace_revision,path,updated_at) VALUES(?,?,?,?) ON CONFLICT(conversation_id) DO UPDATE SET workspace_revision=excluded.workspace_revision,path=excluded.path,updated_at=excluded.updated_at`, string(cmd.ConversationID), next, cmd.Path, time.Now().UTC().Format(time.RFC3339Nano))
		if err != nil {
			return err
		}
		r.Conversation, r.Attachment = c, &a
		r.Workspace = &seam.ConversationWorkspace{ConversationID: cmd.ConversationID, Revision: next, Path: cmd.Path}
		return bumpCatalogRevisionTx(ctx, tx)
	})
}

func copyWorkspaceTx(ctx context.Context, tx *ledger.WriteTx, source, destination seam.OpaqueID) (*seam.ConversationWorkspace, error) {
	value, err := readWorkspaceTx(ctx, tx, source)
	if err != nil || value.Path == "" {
		return nil, err
	}
	copy := &seam.ConversationWorkspace{ConversationID: destination, Revision: 1, Path: value.Path}
	_, err = tx.Exec(ctx, `INSERT INTO conversation_workspaces(conversation_id,workspace_revision,path,updated_at) VALUES(?,?,?,?)`, string(destination), copy.Revision, copy.Path, time.Now().UTC().Format(time.RFC3339Nano))
	return copy, err
}

var _ seam.ConversationWorkspaceStore = (*Store)(nil)
