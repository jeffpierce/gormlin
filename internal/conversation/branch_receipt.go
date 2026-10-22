package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// branchRoute is the model the branch will run on and where it came from.
type branchRoute struct {
	source string
	choice *seam.RouteModelIntent
}

// branchModelChoiceTx keeps a branch on the route the turns it continues
// used. The source's saved choice is copied when it has one. Without one,
// the source shows the route of its newest accepted turn (the shell restores
// it from that frame); the branch has no frames, so that route becomes the
// branch's saved choice instead of a silent fall back to the principal-wide
// default, which could change the model, account or payer.
func branchModelChoiceTx(ctx context.Context, tx *ledger.WriteTx, source, branch seam.OpaqueID) (branchRoute, error) {
	copied, err := copyModelChoiceTx(ctx, tx, source, branch)
	if err != nil {
		return branchRoute{}, err
	}
	if copied != nil {
		var raw string
		if err := tx.QueryRow(ctx, `SELECT choice_json FROM conversation_model_choices WHERE conversation_id=?`, string(branch)).Scan(&raw); err != nil {
			return branchRoute{}, err
		}
		var choice seam.RouteModelIntent
		if json.Unmarshal([]byte(raw), &choice) == nil && choice.SelectionComplete() {
			return branchRoute{source: "saved", choice: &choice}, nil
		}
		return branchRoute{source: "saved"}, nil
	}
	choice, err := newestAcceptedRouteModelTx(ctx, tx, source)
	if err != nil || choice == nil {
		return branchRoute{source: "none"}, err
	}
	if _, err := saveModelChoiceTx(ctx, tx, branch, *choice, ""); err != nil {
		return branchRoute{}, err
	}
	return branchRoute{source: "last_accepted", choice: choice}, nil
}

// newestAcceptedRouteModelTx reads the route-model of the conversation's
// newest accepted turn that recorded a complete selection.
func newestAcceptedRouteModelTx(ctx context.Context, tx *ledger.WriteTx, conversationID seam.OpaqueID) (*seam.RouteModelIntent, error) {
	rows, err := tx.Query(ctx, `SELECT CASE WHEN length(CAST(payload_json AS BLOB))<=? THEN payload_json ELSE '' END
		FROM conversation_frames WHERE conversation_id=? AND schema_version=? AND event_key='accepted'
		ORDER BY conversation_sequence DESC LIMIT 200`, maxJournalPayload, string(conversationID), seam.SchemaAccepted)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var payload string
		if err := rows.Scan(&payload); err != nil {
			return nil, err
		}
		var accepted struct {
			ConversationID seam.OpaqueID              `json:"conversation_id"`
			State          seam.AcceptanceState       `json:"state"`
			RouteModel     *seam.RouteModelCoordinate `json:"selected_route_model"`
		}
		if json.Unmarshal([]byte(payload), &accepted) != nil || accepted.ConversationID != conversationID ||
			accepted.State != seam.AcceptanceAccepted || accepted.RouteModel == nil || !accepted.RouteModel.RouteModelIntent.SelectionComplete() {
			continue
		}
		choice := accepted.RouteModel.RouteModelIntent
		return &choice, nil
	}
	return nil, rows.Err()
}

// sourceCheckpointGenerationTx names the newest context checkpoint of the
// source at or before the branch point. A checkpoint is bound to its
// creator operation in the source conversation, so the branch cannot reuse
// it; the receipt says so instead.
func sourceCheckpointGenerationTx(ctx context.Context, tx *ledger.WriteTx, source seam.OpaqueID, through int) (int, error) {
	var tables int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='conversation_context_checkpoints'`).Scan(&tables); err != nil || tables == 0 {
		return 0, err
	}
	var generation int
	err := tx.QueryRow(ctx, `SELECT covered_generation FROM conversation_context_checkpoints
		WHERE conversation_id=? AND covered_generation<=? AND covered_generation>0
		ORDER BY covered_generation DESC LIMIT 1`, string(source), through).Scan(&generation)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return generation, err
}

// copiedHistoryBytes is the size of the copied message bodies, the history
// the branch's first turn replays.
func copiedHistoryBytes(pairs []branchPair) int64 {
	var total int64
	for _, pair := range pairs {
		total += int64(len(pair.user.Content) + len(pair.assistant.Content))
	}
	return total
}

// logBranchCreated is the branch receipt. What the branch could not carry
// over is a WARN with its reason: the new tab says the same thing.
func (s *Store) logBranchCreated(cmd seam.BranchConversationCommand, result seam.ConversationMutation, route branchRoute, took time.Duration) {
	receipt := seam.ConversationBranchReceipt{}
	if result.Branch != nil {
		receipt = *result.Branch
	}
	attrs := []any{"module", "conversation", "receipt", true, "command_id", cmd.CommandID, "operation_id", result.OperationID,
		"source_conversation_id", cmd.ConversationID, "source_head_id", cmd.ExpectedHeadID, "through_generation", cmd.ThroughGeneration,
		"conversation_id", result.Conversation.ConversationID, "head_id", result.Conversation.HeadID,
		"copied_pairs", receipt.CopiedExchanges, "copied_bytes", receipt.CopiedBytes, "model_choice_source", receipt.ModelChoiceSource,
		"source_checkpoint_generation", receipt.SourceCheckpointGeneration, "omitted_parts", receipt.OmittedParts,
		"transcript_files", s.transcriptFiles != nil, "duration_ms", took.Milliseconds()}
	if route.choice != nil {
		attrs = append(attrs, "account_id", route.choice.AccountID, "route_instance_id", route.choice.RouteInstanceID,
			"billing_lane_id", route.choice.BillingLaneID, "vendor_model_id", route.choice.VendorModelID)
	}
	s.log.Info("conversation.branch.created", attrs...)
	if receipt.SourceCheckpointGeneration > 0 {
		s.log.Warn("conversation.branch.checkpoint_not_inherited", "module", "conversation", "conversation_id", result.Conversation.ConversationID,
			"source_conversation_id", cmd.ConversationID, "source_checkpoint_generation", receipt.SourceCheckpointGeneration,
			"copied_bytes", receipt.CopiedBytes, "reason", "context checkpoints are bound to their creator operation in the source conversation; the branch's first turn sends the whole copied history")
	}
	if receipt.ModelChoiceSource == "none" {
		s.log.Warn("conversation.branch.model_choice_missing", "module", "conversation", "conversation_id", result.Conversation.ConversationID,
			"source_conversation_id", cmd.ConversationID, "reason", "the source has no saved model choice and no accepted turn with a complete route; the branch uses the agent preference or principal default")
	}
}
