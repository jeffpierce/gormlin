package conversation

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// NewConversation starts a chat with the same agent and on the same model
// (ruling gormlin:190) as the chat the operator was in: cmd.FromConversationID,
// or Prime's Main when the caller names none. It moves no Main; only an agent
// that has none yet gets this chat as its first. The model copy runs after the
// catalog commit, so an inheritance failure leaves an ordinary new chat with
// no model (logged) instead of failing the create.
func (s *Store) NewConversation(ctx context.Context, cmd seam.NewConversationCommand) (seam.ConversationMutation, error) {
	from, fromSource := cmd.FromConversationID, "operator_chat"
	result, err := s.catalogAction(ctx, "new", cmd.CatalogActionOwner, cmd, func(ctx context.Context, r *seam.ConversationMutation) error {
		if from == "" {
			from, fromSource = r.StandingRoute.Target.ConversationID, "standing_main"
		}
		chat, err := readCoordinate(ctx, from)
		if err != nil {
			return err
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
		c, err := createRootWithTitleSource(ctx, chat.StandingAgentID, title, source)
		if err != nil {
			return err
		}
		if err = ensureAgentRouteForConversation(ctx, c); err != nil {
			return err
		}
		a, err := openAttachment(ctx, cmd.Endpoint, c.ConversationID)
		if err != nil {
			return err
		}
		r.Conversation, r.Attachment = c, &a
		pinned, muted, revision, err := readPresentation(ctx, cmd.Endpoint, c.ConversationID)
		if err != nil {
			return err
		}
		r.Pinned, r.Muted, r.PresentationRevision = &pinned, &muted, revision
		return nil
	})
	if err == nil {
		_ = s.inheritModelChoice(ctx, from, result.Conversation.ConversationID, inheritCauseNewChat,
			"command_id", cmd.CommandID, "from_source", fromSource, "standing_agent_id", result.Conversation.StandingAgentID) // failure logged inside
	}
	return result, err
}

func (s *Store) ResumeConversation(ctx context.Context, cmd seam.ResumeConversationCommand) (seam.ConversationMutation, error) {
	return s.catalogAction(ctx, "resume", cmd.CatalogActionOwner, cmd, func(ctx context.Context, r *seam.ConversationMutation) error {
		c, err := readCoordinate(ctx, cmd.ConversationID)
		if err != nil {
			return err
		}
		a, err := openAttachment(ctx, cmd.Endpoint, c.ConversationID)
		if err != nil {
			return err
		}
		r.Conversation, r.Attachment = c, &a
		pinned, muted, revision, err := readPresentation(ctx, cmd.Endpoint, c.ConversationID)
		if err != nil {
			return err
		}
		r.Pinned, r.Muted, r.PresentationRevision = &pinned, &muted, revision
		return nil
	})
}

func (s *Store) PromoteConversation(ctx context.Context, cmd seam.PromoteConversationCommand) (seam.ConversationMutation, error) {
	return s.catalogAction(ctx, "promote", cmd.CatalogActionOwner, cmd, func(ctx context.Context, r *seam.ConversationMutation) error {
		c, err := readCoordinate(ctx, cmd.ConversationID)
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
		return selectRoute(ctx, r.StandingRoute, c.ConversationID)
	})
}

// DetachConversation closes the window's attachment. An attachment this
// process no longer holds (closed by archive or delete, or never opened in
// this process) is already detached, so the answer is success with nothing
// closed; a conversation that has left the catalog still has its attachment
// closed.
func (s *Store) DetachConversation(ctx context.Context, cmd seam.DetachConversationCommand) (seam.ConversationMutation, error) {
	return s.catalogAction(ctx, "detach", cmd.CatalogActionOwner, cmd, func(ctx context.Context, r *seam.ConversationMutation) error {
		a, held := liveAttachmentByID(cmd.AttachmentID)
		if !held {
			s.log.Info("conversation: detach applied", "module", "conversation", "command_id", cmd.CommandID,
				"attachment_id", cmd.AttachmentID, "decision", "already_detached", "cause", "attachment_not_held_in_process")
			return nil
		}
		coordinate, err := readCoordinate(ctx, a.ConversationID)
		var typed seam.TypedError
		switch {
		case err == nil:
			r.Conversation = coordinate
		case errors.As(err, &typed) && typed.Code == seam.CodeConversationMissing:
			s.log.Info("conversation: detach applied", "module", "conversation", "command_id", cmd.CommandID,
				"attachment_id", a.AttachmentID, "conversation_id", a.ConversationID, "decision", "close_attachment",
				"cause", "conversation_not_in_catalog")
		default:
			return err
		}
		closed, err := closeAttachment(ctx, a.AttachmentID)
		if err != nil {
			return err
		}
		r.Attachment = &closed
		return nil
	})
}
