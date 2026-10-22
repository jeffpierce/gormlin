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

func (s *Store) NewConversation(ctx context.Context, cmd seam.NewConversationCommand) (seam.ConversationMutation, error) {
	return s.catalogAction(ctx, "new", cmd.CatalogActionOwner, cmd, func(ctx context.Context, tx *ledger.WriteTx, r *seam.ConversationMutation) error {
		if cmd.StandingRouteID == "" || r.StandingRoute.RouteID != cmd.StandingRouteID {
			return catalogError(seam.CodeStandingRouteStale, "route_identity_changed", "The selected Main route no longer exists. Select Main again to start a conversation.")
		}
		title := strings.TrimSpace(cmd.Title)
		if !utf8.ValidString(title) || utf8.RuneCountInString(title) > 200 {
			return catalogError(seam.CodeProtocolUnqualified, "title_invalid", "Conversation title must be valid text of at most 200 characters.")
		}
		source := "explicit"
		if title == "" {
			title = "New conversation"
			source = "pending"
		}
		c, err := createRootWithTitleSourceTx(ctx, tx, r.StandingRoute.Target.StandingAgentID, title, source)
		if err != nil {
			return err
		}
		// The route revision was read under this writer. A UI catalog snapshot
		// is never a prerequisite for creating a new conversation.
		if err = selectRouteTx(ctx, tx, r.StandingRoute, c.ConversationID); err != nil {
			return err
		}
		a, err := openAttachmentTx(ctx, tx, cmd.Endpoint, c.ConversationID)
		if err != nil {
			return err
		}
		r.Conversation, r.Attachment = c, &a
		pinned, muted, revision, err := presentationTx(ctx, tx, cmd.Endpoint, c.ConversationID)
		if err != nil {
			return err
		}
		r.Pinned, r.Muted, r.PresentationRevision = &pinned, &muted, revision
		return nil
	})
}

func (s *Store) ResumeConversation(ctx context.Context, cmd seam.ResumeConversationCommand) (seam.ConversationMutation, error) {
	return s.catalogAction(ctx, "resume", cmd.CatalogActionOwner, cmd, func(ctx context.Context, tx *ledger.WriteTx, r *seam.ConversationMutation) error {
		c, err := coordinateTx(ctx, tx, cmd.ConversationID)
		if err != nil {
			return err
		}
		a, err := openAttachmentTx(ctx, tx, cmd.Endpoint, c.ConversationID)
		if err != nil {
			return err
		}
		r.Conversation, r.Attachment = c, &a
		pinned, muted, revision, err := presentationTx(ctx, tx, cmd.Endpoint, c.ConversationID)
		if err != nil {
			return err
		}
		r.Pinned, r.Muted, r.PresentationRevision = &pinned, &muted, revision
		return nil
	})
}

func (s *Store) PromoteConversation(ctx context.Context, cmd seam.PromoteConversationCommand) (seam.ConversationMutation, error) {
	return s.catalogAction(ctx, "promote", cmd.CatalogActionOwner, cmd, func(ctx context.Context, tx *ledger.WriteTx, r *seam.ConversationMutation) error {
		if err := checkRouteIdentity(r.StandingRoute, cmd.StandingRouteID); err != nil {
			return err
		}
		c, err := coordinateTx(ctx, tx, cmd.ConversationID)
		if err != nil {
			return err
		}
		if c.StandingAgentID != r.StandingRoute.Target.StandingAgentID {
			return catalogError(seam.CodeConversationMissing, "target_agent_mismatch", "The target conversation belongs to a different standing agent.")
		}
		r.Conversation = c
		if c.ConversationID == r.StandingRoute.Target.ConversationID {
			return nil
		}
		return selectRouteTx(ctx, tx, r.StandingRoute, c.ConversationID)
	})
}

func (s *Store) DetachConversation(ctx context.Context, cmd seam.DetachConversationCommand) (seam.ConversationMutation, error) {
	return s.catalogAction(ctx, "detach", cmd.CatalogActionOwner, cmd, func(ctx context.Context, tx *ledger.WriteTx, r *seam.ConversationMutation) error {
		a, err := scanAttachment(tx.QueryRow(ctx, `SELECT `+attachmentColumns+` FROM conversation_attachments WHERE attachment_id=?`, string(cmd.AttachmentID)))
		if errors.Is(err, sql.ErrNoRows) {
			return catalogError(seam.CodeAttachmentStale, "attachment_missing", "The attachment no longer exists.")
		}
		if err != nil {
			return err
		}
		a, err = validateAttachmentTx(ctx, tx, seam.AttachmentCoordinate{Endpoint: cmd.Endpoint, AttachmentID: cmd.AttachmentID,
			AttachmentRevision: cmd.ExpectedAttachmentRevision, ConversationID: a.ConversationID})
		if err != nil {
			return err
		}
		r.Conversation, err = coordinateTx(ctx, tx, a.ConversationID)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE conversation_attachments SET closed=1,closed_at=?,attachment_revision=attachment_revision+1 WHERE attachment_id=? AND attachment_revision=? AND closed=0`, time.Now().UTC().Format(time.RFC3339Nano), string(a.AttachmentID), a.Revision)
		if err != nil {
			return err
		}
		a.Closed, a.Revision = true, a.Revision+1
		r.Attachment = &a
		return nil
	})
}
