package conversation

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// maxBranchGenerations bounds one copy so a branch stays one short writer
// transaction; longer histories are refused with a named cause.
const maxBranchGenerations = 5000

type branchPair struct {
	generation      int64
	user, assistant Message
}

// BranchConversation creates a new conversation holding a copy of the
// source's committed pairs through cmd.ThroughGeneration. The source is not
// changed. The copy gets new message, head and conversation identities; it
// shares no provider context, operation, receipt or native thread with the
// source, so its next turn replays the copied history to the provider.
// Provenance is the parent conversation and the source head at the branch
// point (conversation_metadata.parent_conversation_id / branch_head_id).
func (s *Store) BranchConversation(ctx context.Context, cmd seam.BranchConversationCommand) (seam.ConversationMutation, error) {
	if replay, ok, err := s.readCatalogReplay(ctx, "branch", cmd.CatalogActionOwner, cmd); err != nil || ok {
		return replay, err
	}
	if cmd.ThroughGeneration < 0 || cmd.ThroughGeneration > cmd.ExpectedConversationGeneration {
		return seam.ConversationMutation{}, catalogError(seam.CodeProtocolUnqualified, "branch_point_invalid",
			"The branch point must be a committed message of this conversation.")
	}
	if cmd.ThroughGeneration > maxBranchGenerations {
		return seam.ConversationMutation{}, catalogError(seam.CodeProtocolUnqualified, "branch_too_long",
			fmt.Sprintf("Branching copies at most %d exchanges; choose an earlier message or use Summarize context first.", maxBranchGenerations))
	}
	if cmd.Title != "" && (!utf8.ValidString(cmd.Title) || utf8.RuneCountInString(cmd.Title) > 200) {
		return seam.ConversationMutation{}, catalogError(seam.CodeProtocolUnqualified, "title_invalid", "Conversation title must be valid text of at most 200 characters.")
	}
	// Committed generations never change, so the history is read before the
	// writer opens; the writer then re-checks the exact head the operator saw.
	source, err := loadTranscriptWithFiles(ctx, s.ledger, string(cmd.ConversationID), s.transcriptFiles)
	if err != nil {
		return seam.ConversationMutation{}, err
	}
	pairs, err := branchPairs(source, int64(cmd.ThroughGeneration))
	if err != nil {
		return seam.ConversationMutation{}, err
	}
	started := time.Now()
	var route branchRoute
	receipt := &seam.ConversationBranchReceipt{CopiedExchanges: len(pairs), CopiedBytes: copiedHistoryBytes(pairs), OmittedParts: cmd.OmittedParts}
	result, err := s.catalogAction(ctx, "branch", cmd.CatalogActionOwner, cmd, func(ctx context.Context, tx *ledger.WriteTx, r *seam.ConversationMutation) error {
		if _, err := validateAttachmentTx(ctx, tx, seam.AttachmentCoordinate{Endpoint: cmd.Endpoint, AttachmentID: cmd.AttachmentID, AttachmentRevision: cmd.ExpectedAttachmentRevision, ConversationID: cmd.ConversationID}); err != nil {
			return err
		}
		origin, err := coordinateTx(ctx, tx, cmd.ConversationID)
		if err != nil {
			return err
		}
		if origin.HeadID != cmd.ExpectedHeadID || origin.Generation != cmd.ExpectedConversationGeneration {
			return catalogError(seam.CodeCatalogStale, "source_head_changed", "The source conversation changed; refresh it before branching.")
		}
		var branchHead string
		if err := tx.QueryRow(ctx, `SELECT head_id FROM conversation_heads WHERE conversation_id=? AND generation=?`,
			string(cmd.ConversationID), cmd.ThroughGeneration).Scan(&branchHead); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return catalogError(seam.CodeProtocolUnqualified, "branch_point_missing", "The chosen message has no saved head to branch from.")
			}
			return err
		}
		title := strings.TrimSpace(cmd.Title)
		if title == "" {
			if err := tx.QueryRow(ctx, `SELECT title FROM conversation_metadata WHERE conversation_id=?`, string(cmd.ConversationID)).Scan(&title); err != nil {
				return err
			}
			title = "Branch of " + title
		}
		root, err := parentRootTx(ctx, tx, cmd.ConversationID)
		if err != nil {
			return err
		}
		branch, err := createRootTx(ctx, tx, origin.StandingAgentID, title)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE conversation_metadata SET root_conversation_id=?,parent_conversation_id=?,branch_head_id=? WHERE conversation_id=?`,
			string(root), string(cmd.ConversationID), branchHead, string(branch.ConversationID)); err != nil {
			return err
		}
		if err := copyBranchHistoryTx(ctx, tx, s.transcriptFiles, string(branch.ConversationID), pairs); err != nil {
			return err
		}
		attachment, err := openAttachmentTx(ctx, tx, cmd.Endpoint, branch.ConversationID)
		if err != nil {
			return err
		}
		workspace, err := copyWorkspaceTx(ctx, tx, cmd.ConversationID, branch.ConversationID)
		if err != nil {
			return err
		}
		if route, err = branchModelChoiceTx(ctx, tx, cmd.ConversationID, branch.ConversationID); err != nil {
			return err
		}
		receipt.ModelChoiceSource = route.source
		if route.choice != nil {
			receipt.VendorModelID = route.choice.VendorModelID
		}
		if receipt.SourceCheckpointGeneration, err = sourceCheckpointGenerationTx(ctx, tx, cmd.ConversationID, cmd.ThroughGeneration); err != nil {
			return err
		}
		r.Branch = receipt
		if r.Conversation, err = coordinateTx(ctx, tx, branch.ConversationID); err != nil {
			return err
		}
		r.Attachment, r.Workspace = &attachment, workspace
		return bumpCatalogRevisionTx(ctx, tx)
	})
	if err != nil {
		return result, err
	}
	s.logBranchCreated(cmd, result, route, time.Since(started))
	return result, nil
}

// branchPairs takes the committed user/assistant pair of every generation
// through the branch point; a gap is refused rather than copied as a hole.
func branchPairs(source Transcript, through int64) ([]branchPair, error) {
	byGeneration := make(map[int64]*branchPair, through)
	for _, message := range source.Messages {
		if message.Generation < 1 || message.Generation > through {
			continue
		}
		pair := byGeneration[message.Generation]
		if pair == nil {
			pair = &branchPair{generation: message.Generation}
			byGeneration[message.Generation] = pair
		}
		switch message.Role {
		case "user":
			pair.user = message
		case "assistant":
			pair.assistant = message
		}
	}
	pairs := make([]branchPair, 0, through)
	for generation := int64(1); generation <= through; generation++ {
		pair := byGeneration[generation]
		if pair == nil || pair.user.MessageID == "" || pair.assistant.MessageID == "" {
			return nil, catalogError(seam.CodeProtocolUnqualified, "branch_history_incomplete",
				fmt.Sprintf("Exchange %d of the source has no complete saved message pair, so it cannot be copied.", generation))
		}
		pairs = append(pairs, *pair)
	}
	return pairs, nil
}
