package conversation

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const maxPresentationUpdates = 100

// SetConversationTabPreference changes one tab's pin or mute in the primary window's
// saved state. Pins are exclusive per endpoint: pinning replaces the
// previous pinned tab, and the replacement is reported to the caller.
func (s *Store) SetConversationTabPreference(ctx context.Context, cmd seam.ConversationTabPreferenceCommand) (seam.ConversationMutation, error) {
	action := "tab-pin"
	if cmd.Muted != nil {
		action = "tab-mute"
	}
	if (cmd.Pinned == nil) == (cmd.Muted == nil) {
		return seam.ConversationMutation{}, catalogError(seam.CodeProtocolUnqualified, "presentation_field", "A tab preference changes exactly one field.")
	}
	return s.catalogAction(ctx, action, cmd.CatalogActionOwner, cmd, func(ctx context.Context, r *seam.ConversationMutation) error {
		a, err := validateAttachment(ctx, cmd.AttachmentID)
		if err != nil {
			return err
		}
		c, err := readCoordinate(ctx, cmd.ConversationID)
		if err != nil {
			return err
		}
		pinned, muted, revision, err := readPresentation(ctx, cmd.Endpoint, cmd.ConversationID)
		if err != nil {
			return err
		}
		var replacements []seam.ConversationPresentationUpdate
		if cmd.Pinned != nil && *cmd.Pinned {
			if replacements, err = hub.otherPins(cmd.ConversationID); err != nil {
				return err
			}
			if len(replacements) > maxPresentationUpdates {
				return catalogError(seam.CodeProtocolUnqualified, "presentation_updates_capacity", "Too many conversations are pinned. Unpin another conversation before pinning this one.")
			}
		}
		if cmd.Pinned != nil {
			pinned = *cmd.Pinned
		} else {
			muted = *cmd.Muted
		}
		revision++
		if err = hub.savePresentation(cmd.ConversationID, presentationState{revision: revision, pinned: pinned, muted: muted}, replacements); err != nil {
			return err
		}
		r.Conversation, r.Attachment = c, &a
		r.Pinned, r.Muted, r.PresentationRevision = &pinned, &muted, revision
		r.PresentationUpdates = replacements
		return nil
	})
}

func (s *Store) DuplicateConversation(ctx context.Context, cmd seam.DuplicateConversationCommand) (seam.ConversationMutation, error) {
	var copied *copiedModelChoice
	result, err := s.catalogAction(ctx, "duplicate", cmd.CatalogActionOwner, cmd, func(ctx context.Context, r *seam.ConversationMutation) error {
		if _, err := validateAttachment(ctx, cmd.AttachmentID); err != nil {
			return err
		}
		source, err := readCoordinate(ctx, cmd.ConversationID)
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
			facts, factsErr := readConversationFacts(ctx, source.ConversationID)
			if factsErr != nil {
				return factsErr
			}
			// Duplicate is an empty branch with ancestry (project lead, 2026-09-24); the
			// title must not imply the transcript was copied.
			title = "Branch of " + facts.Title
		}
		root, err := parentRoot(ctx, source.ConversationID)
		if err != nil {
			return err
		}
		copy, err := createRoot(ctx, source.StandingAgentID, title)
		if err != nil {
			return err
		}
		if err = setConversationLineage(ctx, copy.ConversationID, root, source.ConversationID, source.HeadID); err != nil {
			return err
		}
		attachment, err := openAttachment(ctx, cmd.Endpoint, copy.ConversationID)
		if err != nil {
			return err
		}
		workspace, err := copyWorkspace(ctx, source.ConversationID, copy.ConversationID)
		if err != nil {
			return err
		}
		copied, err = copyModelChoice(ctx, source.ConversationID, copy.ConversationID)
		if err != nil {
			return err
		}
		r.Conversation, r.Attachment = copy, &attachment
		r.Workspace = workspace
		return bumpCatalogRevision(ctx)
	})
	if err == nil && copied != nil {
		s.log.Info("conversation.model_choice.copied", "module", "conversation", "source_conversation_id", cmd.ConversationID,
			"conversation_id", result.Conversation.ConversationID, "revision", copied.revision)
	}
	return result, err
}

// readPresentation reads one tab's saved pin/mute state; a tab with no saved
// preference is unpinned, unmuted at revision 0.
func readPresentation(_ context.Context, _ seam.SurfaceEndpoint, conversationID seam.OpaqueID) (bool, bool, int64, error) {
	st, err := hub.presentationOf(conversationID)
	return st.pinned, st.muted, st.revision, err
}
