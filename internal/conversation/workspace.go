package conversation

import (
	"context"
	"fmt"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/workspace"
)

// workspaceEntry is one conversation's selected workspace in settings.json.
type workspaceEntry struct {
	Path     string `json:"path"`
	Revision int64  `json:"revision"`
}

func (h *contextHub) workspaceOf(id seam.OpaqueID) (workspaceEntry, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	hs, err := h.homes()
	if err != nil {
		return workspaceEntry{}, err
	}
	saved := map[string]workspaceEntry{}
	if _, err = hs.Settings.Read(sectionWorkspaces, &saved); err != nil {
		return workspaceEntry{}, fmt.Errorf("conversation: read workspaces: %w", err)
	}
	return saved[string(id)], nil
}

func (h *contextHub) setWorkspace(id seam.OpaqueID, entry workspaceEntry) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	hs, err := h.homes()
	if err != nil {
		return err
	}
	saved := map[string]workspaceEntry{}
	if _, err = hs.Settings.Read(sectionWorkspaces, &saved); err != nil {
		return fmt.Errorf("conversation: read workspaces: %w", err)
	}
	saved[string(id)] = entry
	if err = hs.Settings.Write(sectionWorkspaces, saved); err != nil {
		return fmt.Errorf("conversation: persist workspace of %s: %w", id, err)
	}
	h.log.Info("conversation: workspace set", "module", "conversation", "conversation_id", id, "workspace_revision", entry.Revision)
	return nil
}

// fenceAcceptedWorkspaceTx is kept for its callers; the workspace selector read
// at admission is the operator's own and is not re-compared at commit.
func fenceAcceptedWorkspaceTx(_ context.Context, _ seam.SendCommand, _ seam.Accepted) error {
	return nil
}

func readWorkspaceTx(_ context.Context, id seam.OpaqueID) (seam.ConversationWorkspace, error) {
	entry, err := hub.workspaceOf(id)
	return seam.ConversationWorkspace{ConversationID: id, Revision: entry.Revision, Path: entry.Path}, err
}

func (s *Store) ReadConversationWorkspace(ctx context.Context, id seam.OpaqueID) (seam.ConversationWorkspace, error) {
	return readWorkspaceTx(ctx, id)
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

func (s *Store) SetConversationWorkspace(ctx context.Context, cmd seam.SetConversationWorkspaceCommand) (seam.ConversationMutation, error) {
	if cmd.Path != "" {
		if err := validateWorkspacePath(cmd.Path); err != nil {
			return seam.ConversationMutation{}, err
		}
	}
	return s.catalogAction(ctx, "workspace-set", cmd.CatalogActionOwner, cmd, func(ctx context.Context, r *seam.ConversationMutation) error {
		a, err := validateAttachmentTx(ctx, seam.AttachmentCoordinate{Endpoint: cmd.Endpoint, AttachmentID: cmd.AttachmentID, AttachmentRevision: cmd.ExpectedAttachmentRevision, ConversationID: cmd.ConversationID})
		if err != nil {
			return err
		}
		c, err := coordinateTx(ctx, cmd.ConversationID)
		if err != nil {
			return err
		}
		current, err := readWorkspaceTx(ctx, cmd.ConversationID)
		if err != nil {
			return err
		}
		next := current.Revision + 1
		if err = hub.setWorkspace(cmd.ConversationID, workspaceEntry{Path: cmd.Path, Revision: next}); err != nil {
			return err
		}
		r.Conversation, r.Attachment = c, &a
		r.Workspace = &seam.ConversationWorkspace{ConversationID: cmd.ConversationID, Revision: next, Path: cmd.Path}
		return bumpCatalogRevisionTx(ctx)
	})
}

func copyWorkspaceTx(ctx context.Context, source, destination seam.OpaqueID) (*seam.ConversationWorkspace, error) {
	value, err := readWorkspaceTx(ctx, source)
	if err != nil || value.Path == "" {
		return nil, err
	}
	copy := &seam.ConversationWorkspace{ConversationID: destination, Revision: 1, Path: value.Path}
	return copy, hub.setWorkspace(destination, workspaceEntry{Path: copy.Path, Revision: copy.Revision})
}

var _ seam.ConversationWorkspaceStore = (*Store)(nil)
