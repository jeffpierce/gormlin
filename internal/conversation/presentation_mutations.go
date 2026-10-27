package conversation

import (
	"context"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const maxPresentationUpdates = 100

// SetConversationTabPreference changes one tab's pin or mute for one live
// endpoint incarnation. Pins are exclusive per endpoint: pinning replaces the
// previous pinned tab, and the replacement is reported to the caller.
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
			replacements = hub.otherPins(cmd.Endpoint, cmd.ConversationID)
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
		hub.setPresentation(cmd.Endpoint, cmd.ConversationID, presentationState{revision: revision, pinned: pinned, muted: muted})
		for _, update := range replacements {
			hub.setPresentation(cmd.Endpoint, update.ConversationID, presentationState{revision: update.PresentationRevision, muted: update.Muted})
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
		if _, err := validateAttachmentTx(ctx, tx, seam.AttachmentCoordinate{Endpoint: cmd.Endpoint, AttachmentID: cmd.AttachmentID, AttachmentRevision: cmd.ExpectedAttachmentRevision, ConversationID: cmd.ConversationID}); err != nil {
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
			facts, factsErr := readConversationFacts(ctx, source.ConversationID)
			if factsErr != nil {
				return factsErr
			}
			// Duplicate is an empty branch with ancestry (Jeff 2026-09-24); the
			// title must not imply the transcript was copied.
			title = "Branch of " + facts.Title
		}
		root, err := parentRootTx(ctx, tx, source.ConversationID)
		if err != nil {
			return err
		}
		copy, err := createRootTx(ctx, tx, source.StandingAgentID, title)
		if err != nil {
			return err
		}
		if err = setConversationLineage(ctx, copy.ConversationID, root, source.ConversationID, source.HeadID); err != nil {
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
		return bumpCatalogRevisionTx(ctx, tx)
	})
	if err == nil && copied != nil {
		s.log.Info("conversation.model_choice.copied", "module", "conversation", "source_conversation_id", cmd.ConversationID,
			"conversation_id", result.Conversation.ConversationID, "revision", copied.revision)
	}
	return result, err
}

// presentationTx reads one tab's pin/mute state; an unseen tab is unpinned,
// unmuted at revision 0.
func presentationTx(_ context.Context, _ catalogReader, endpoint seam.SurfaceEndpoint, conversationID seam.OpaqueID) (bool, bool, int64, error) {
	st := hub.presentationOf(endpoint, conversationID)
	return st.pinned, st.muted, st.revision, nil
}

func (h *contextHub) presentationOf(endpoint seam.SurfaceEndpoint, conversationID seam.OpaqueID) presentationState {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.presentation[presentationKey{endpoint.EndpointID, endpoint.Generation, conversationID}]
}

func (h *contextHub) setPresentation(endpoint seam.SurfaceEndpoint, conversationID seam.OpaqueID, st presentationState) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.presentation[presentationKey{endpoint.EndpointID, endpoint.Generation, conversationID}] = st
}

// otherPins lists the endpoint's pinned tabs other than conversationID, as the
// unpin updates a new pin implies.
func (h *contextHub) otherPins(endpoint seam.SurfaceEndpoint, conversationID seam.OpaqueID) []seam.ConversationPresentationUpdate {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []seam.ConversationPresentationUpdate
	for key, st := range h.presentation {
		if key.endpoint == endpoint.EndpointID && key.generation == endpoint.Generation && key.convo != conversationID && st.pinned {
			out = append(out, seam.ConversationPresentationUpdate{ConversationID: key.convo, Pinned: false, Muted: st.muted, PresentationRevision: st.revision + 1})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ConversationID < out[j].ConversationID })
	return out
}
