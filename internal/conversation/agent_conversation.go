package conversation

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

var errAgentConfigChangedDuringCreate = errors.New("agent configuration changed during conversation creation")

// NewAgentConversation opens a fresh root under a configured identity without
// changing the independent prime standing route or its Main conversation.
func (s *Store) NewAgentConversation(ctx context.Context, cmd seam.NewAgentConversationCommand) (seam.ConversationMutation, error) {
	if cmd.CommandID == "" {
		return seam.ConversationMutation{}, catalogError(seam.CodeConversationActionConflict, "command_missing", "A conversation action requires a command identity.")
	}
	if replay, ok, err := s.readCatalogReplay(ctx, "agent-new", cmd.CatalogActionOwner, cmd); err != nil || ok {
		return replay, err
	}
	for attempt := 0; attempt < 4; attempt++ {
		revision, prepared, prepareErr := s.prepareCurrentAgentDefinition(ctx, cmd.StandingAgentID)
		if prepareErr != nil {
			return seam.ConversationMutation{}, prepareErr
		}
		result, err := s.catalogAction(ctx, "agent-new", cmd.CatalogActionOwner, cmd, func(ctx context.Context, tx *ledger.WriteTx, r *seam.ConversationMutation) error {
			snapshot, err := activeConfigTx(ctx, tx)
			if err != nil {
				return err
			}
			if s.standingAuthority != nil && snapshot.Revision != revision {
				return errAgentConfigChangedDuringCreate
			}
			definition, err := s.verifyAgentDefinitionTx(ctx, tx, snapshot.Revision, cmd.StandingAgentID, prepared)
			if err != nil {
				return err
			}
			if definition == nil {
				return catalogError(seam.CodeAgentUnavailable, "agent_unconfigured", "This agent has no current definition. Add one in Admin before opening a conversation.")
			}
			if !definition.Enabled {
				return catalogError(seam.CodeAgentDisabled, "agent_disabled", "This agent is disabled. Enable it in Admin before opening a conversation.")
			}
			s.log.Info("conversation: current agent definition selected", "module", "conversation",
				"command_id", cmd.CommandID, "standing_agent_id", cmd.StandingAgentID,
				"config_revision", snapshot.Revision, "definition_revision", definition.Revision)
			title := strings.TrimSpace(cmd.Title)
			if !utf8.ValidString(title) || utf8.RuneCountInString(title) > 200 {
				return catalogError(seam.CodeProtocolUnqualified, "title_invalid", "Conversation title must be valid text of at most 200 characters.")
			}
			source := "explicit"
			if title == "" {
				title = definition.DisplayName
				source = "pending"
			}
			coordinate, err := createRootWithTitleSourceTx(ctx, tx, cmd.StandingAgentID, title, source)
			if err != nil {
				return err
			}
			if err := ensureAgentRouteForConversationTx(ctx, tx, coordinate); err != nil {
				return err
			}
			attachment, err := openAttachmentTx(ctx, tx, cmd.Endpoint, coordinate.ConversationID)
			if err != nil {
				return err
			}
			if err := bumpCatalogRevisionTx(ctx, tx); err != nil {
				return err
			}
			r.Conversation, r.Attachment = coordinate, &attachment
			return nil
		})
		if !errors.Is(err, errAgentConfigChangedDuringCreate) {
			return result, err
		}
		s.log.Info("conversation: agent configuration changed during creation; retrying current definition", "module", "conversation",
			"command_id", cmd.CommandID, "standing_agent_id", cmd.StandingAgentID, "attempt", attempt+1)
	}
	return seam.ConversationMutation{}, catalogError(seam.CodeAgentUnavailable, "agent_definition_changing", "This agent's definition kept changing while the conversation opened. Try once more.")
}

// Child admission shares the writer and exact configuration revision already
// used for its binding validation. Unconfigured historical identities survive.
func (s *Store) validateChildDefinition(ctx context.Context, tx *ledger.WriteTx, revision uint64, id seam.OpaqueID, prepared *config.PreparedStandingAgent) error {
	definition, err := s.verifyAgentDefinitionTx(ctx, tx, revision, id, prepared)
	if err != nil {
		return err
	}
	if definition != nil && !definition.Enabled {
		return catalogError(seam.CodeAgentDisabled, "child_agent_disabled", "The requested child agent is disabled.")
	}
	return nil
}

var _ seam.AgentConversationControl = (*Store)(nil)
