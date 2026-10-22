package conversation

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const maxPresentationUpdates = 100

func (s *Store) SetConversationTabPreference(ctx context.Context, cmd seam.ConversationTabPreferenceCommand) (seam.ConversationMutation, error) {
	action := "tab-pin"
	if cmd.Muted != nil {
		action = "tab-mute"
	}
	if (cmd.Pinned == nil) == (cmd.Muted == nil) {
		return seam.ConversationMutation{}, catalogError(seam.CodeProtocolUnqualified, "presentation_field", "A tab preference changes exactly one field.")
	}
	return s.catalogAction(ctx, action, cmd.CatalogActionOwner, cmd, func(ctx context.Context, tx *ledger.WriteTx, r *seam.ConversationMutation) error {
		a, err := validateAttachmentTx(ctx, tx, seam.AttachmentCoordinate{Endpoint: cmd.Endpoint, AttachmentID: cmd.AttachmentID, AttachmentRevision: cmd.ExpectedAttachmentRevision, ConversationID: cmd.ConversationID})
		if err != nil {
			return err
		}
		c, err := coordinateTx(ctx, tx, cmd.ConversationID)
		if err != nil {
			return err
		}
		pinned, muted, revision, err := presentationTx(ctx, tx, cmd.Endpoint, cmd.ConversationID)
		if err != nil {
			return err
		}
		if cmd.ExpectedPresentationRevision != revision {
			return catalogError(seam.CodeCatalogStale, "presentation_revision_mismatch", "The conversation tab state changed; refresh it before retrying.")
		}
		var replacements []seam.ConversationPresentationUpdate
		if cmd.Pinned != nil && *cmd.Pinned {
			var count int
			if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM conversation_tab_presentation WHERE endpoint_id=? AND endpoint_generation=? AND conversation_id<>? AND pinned=1`, string(cmd.Endpoint.EndpointID), cmd.Endpoint.Generation, string(cmd.ConversationID)).Scan(&count); err != nil {
				return err
			}
			if count > maxPresentationUpdates {
				return catalogError(seam.CodeProtocolUnqualified, "presentation_updates_capacity", "Too many conversations are pinned. Unpin another conversation before pinning this one.")
			}
			rows, err := tx.Query(ctx, `SELECT conversation_id,muted,presentation_revision FROM conversation_tab_presentation WHERE endpoint_id=? AND endpoint_generation=? AND conversation_id<>? AND pinned=1 ORDER BY conversation_id`, string(cmd.Endpoint.EndpointID), cmd.Endpoint.Generation, string(cmd.ConversationID))
			if err != nil {
				return err
			}
			for rows.Next() {
				var id string
				var otherMuted int
				var otherRevision int64
				if err := rows.Scan(&id, &otherMuted, &otherRevision); err != nil {
					rows.Close()
					return err
				}
				replacements = append(replacements, seam.ConversationPresentationUpdate{ConversationID: seam.OpaqueID(id), Pinned: false, Muted: otherMuted == 1, PresentationRevision: otherRevision + 1})
			}
			if err := rows.Close(); err != nil {
				return err
			}
			if err := rows.Err(); err != nil {
				return err
			}
		}
		if cmd.Pinned != nil {
			pinned = *cmd.Pinned
		} else {
			muted = *cmd.Muted
		}
		revision++
		_, err = tx.Exec(ctx, `INSERT INTO conversation_tab_presentation(endpoint_id,endpoint_generation,conversation_id,presentation_revision,pinned,muted,updated_at) VALUES(?,?,?,?,?,?,?) ON CONFLICT(endpoint_id,endpoint_generation,conversation_id) DO UPDATE SET presentation_revision=excluded.presentation_revision,pinned=excluded.pinned,muted=excluded.muted,updated_at=excluded.updated_at`, string(cmd.Endpoint.EndpointID), cmd.Endpoint.Generation, string(cmd.ConversationID), revision, boolInt(pinned), boolInt(muted), time.Now().UTC().Format(time.RFC3339Nano))
		if err != nil {
			return err
		}
		for _, update := range replacements {
			if _, err := tx.Exec(ctx, `UPDATE conversation_tab_presentation SET presentation_revision=?,pinned=0,updated_at=? WHERE endpoint_id=? AND endpoint_generation=? AND conversation_id=? AND pinned=1`, update.PresentationRevision, time.Now().UTC().Format(time.RFC3339Nano), string(cmd.Endpoint.EndpointID), cmd.Endpoint.Generation, string(update.ConversationID)); err != nil {
				return err
			}
		}
		r.Conversation, r.Attachment = c, &a
		r.Pinned, r.Muted, r.PresentationRevision = &pinned, &muted, revision
		r.PresentationUpdates = replacements
		return nil
	})
}

func (s *Store) DuplicateConversation(ctx context.Context, cmd seam.DuplicateConversationCommand) (seam.ConversationMutation, error) {
	var copied *copiedModelChoice
	result, err := s.catalogAction(ctx, "duplicate", cmd.CatalogActionOwner, cmd, func(ctx context.Context, tx *ledger.WriteTx, r *seam.ConversationMutation) error {
		a, err := validateAttachmentTx(ctx, tx, seam.AttachmentCoordinate{Endpoint: cmd.Endpoint, AttachmentID: cmd.AttachmentID, AttachmentRevision: cmd.ExpectedAttachmentRevision, ConversationID: cmd.ConversationID})
		if err != nil {
			return err
		}
		source, err := coordinateTx(ctx, tx, cmd.ConversationID)
		if err != nil {
			return err
		}
		if source.HeadID != cmd.ExpectedHeadID || source.Generation != cmd.ExpectedConversationGeneration {
			return catalogError(seam.CodeCatalogStale, "source_head_changed", "The source conversation changed; refresh it before duplicating.")
		}
		if cmd.Title != "" && (!utf8.ValidString(cmd.Title) || utf8.RuneCountInString(cmd.Title) > 200) {
			return catalogError(seam.CodeProtocolUnqualified, "title_invalid", "Conversation title must be valid text of at most 200 characters.")
		}
		title := strings.TrimSpace(cmd.Title)
		if title == "" {
			if err = tx.QueryRow(ctx, `SELECT title FROM conversation_metadata WHERE conversation_id=?`, string(source.ConversationID)).Scan(&title); err != nil {
				return err
			}
			// Duplicate is an empty branch with ancestry (Jeff 2026-09-24); the
			// title must not imply the transcript was copied.
			title = "Branch of " + title
		}
		root, err := parentRootTx(ctx, tx, source.ConversationID)
		if err != nil {
			return err
		}
		copy, err := createRootTx(ctx, tx, source.StandingAgentID, title)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE conversation_metadata SET root_conversation_id=?,parent_conversation_id=?,branch_head_id=? WHERE conversation_id=?`, string(root), string(source.ConversationID), string(source.HeadID), string(copy.ConversationID)); err != nil {
			return err
		}
		attachment, err := openAttachmentTx(ctx, tx, cmd.Endpoint, copy.ConversationID)
		if err != nil {
			return err
		}
		workspace, err := copyWorkspaceTx(ctx, tx, source.ConversationID, copy.ConversationID)
		if err != nil {
			return err
		}
		copied, err = copyModelChoiceTx(ctx, tx, source.ConversationID, copy.ConversationID)
		if err != nil {
			return err
		}
		r.Conversation, r.Attachment = copy, &attachment
		r.Workspace = workspace
		_ = a
		return bumpCatalogRevisionTx(ctx, tx)
	})
	if err == nil && copied != nil {
		s.log.Info("conversation.model_choice.copied", "module", "conversation", "source_conversation_id", cmd.ConversationID,
			"conversation_id", result.Conversation.ConversationID, "revision", copied.revision)
	}
	return result, err
}

func presentationTx(ctx context.Context, q catalogReader, endpoint seam.SurfaceEndpoint, conversationID seam.OpaqueID) (bool, bool, int64, error) {
	var pinned, muted int
	var revision int64
	err := q.QueryRow(ctx, `SELECT pinned,muted,presentation_revision FROM conversation_tab_presentation WHERE endpoint_id=? AND endpoint_generation=? AND conversation_id=?`, string(endpoint.EndpointID), endpoint.Generation, string(conversationID)).Scan(&pinned, &muted, &revision)
	if errors.Is(err, sql.ErrNoRows) {
		return false, false, 0, nil
	}
	return pinned == 1, muted == 1, revision, err
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
