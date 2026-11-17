package conversation

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// branchRoute is the model the branch will run on and where it came from.
type branchRoute struct {
	source seam.BranchModelChoiceSource
	choice *seam.RouteModelIntent
}

// branchModelChoice keeps a branch on the route the turns it continues
// used. The source's saved choice is copied when it has one. Without one,
// the source shows the route of its newest accepted turn (the shell restores
// it from that frame); the branch has no frames, so that route becomes the
// branch's saved choice instead of a silent fall back to the principal-wide
// default, which could change the model, account or payer.
func branchModelChoice(ctx context.Context, source, branch seam.OpaqueID) (branchRoute, error) {
	copied, err := copyModelChoice(ctx, source, branch)
	if err != nil {
		return branchRoute{}, err
	}
	if copied != nil {
		choice, err := savedBranchChoice(ctx, branch)
		if err != nil {
			return branchRoute{}, err
		}
		if choice != nil && choice.SelectionComplete() {
			return branchRoute{source: "saved", choice: choice}, nil
		}
		return branchRoute{source: "saved"}, nil
	}
	// A choice may have been saved to the new branch while the parent choice
	// was being read. Report that choice and do not invent a fallback.
	if existing, found, err := loadConversationChoice(ctx, branch); err != nil {
		return branchRoute{}, err
	} else if found {
		if existing.route != nil && existing.route.SelectionComplete() {
			return branchRoute{source: "saved", choice: existing.route}, nil
		}
		return branchRoute{source: "saved"}, nil
	}
	choice, err := newestAcceptedRouteModel(ctx, source)
	if err != nil || choice == nil {
		return branchRoute{source: "none"}, err
	}
	_, selected, changed, err := mutateConversationChoice(ctx, branch, func(prior liveModelChoice, found bool) (liveModelChoice, bool) {
		if found {
			return prior, false
		}
		prior.route = routeModelIntentPointer(*choice)
		return prior, true
	})
	if err != nil {
		return branchRoute{}, err
	}
	if !changed {
		if selected.route != nil && selected.route.SelectionComplete() {
			return branchRoute{source: "saved", choice: selected.route}, nil
		}
		return branchRoute{source: "saved"}, nil
	}
	return branchRoute{source: "last_accepted", choice: choice}, nil
}

// newestAcceptedRouteModel reads the route-model of the conversation's
// newest accepted turn that recorded a complete selection. Accepted frames are
// in process, so only this process's turns are visible.
func newestAcceptedRouteModel(_ context.Context, conversationID seam.OpaqueID) (*seam.RouteModelIntent, error) {
	frames := journalFramesAfter(string(conversationID), 0)
	for i := len(frames) - 1; i >= 0; i-- {
		f := frames[i]
		if f.SchemaVersion != seam.SchemaAccepted || f.EventKey != "accepted" || len(f.Payload) > maxJournalPayload {
			continue
		}
		var accepted struct {
			ConversationID seam.OpaqueID              `json:"conversation_id"`
			State          seam.AcceptanceState       `json:"state"`
			RouteModel     *seam.RouteModelCoordinate `json:"selected_route_model"`
		}
		if json.Unmarshal(f.Payload, &accepted) != nil || accepted.ConversationID != conversationID ||
			accepted.State != seam.AcceptanceAccepted || accepted.RouteModel == nil || !accepted.RouteModel.RouteModelIntent.SelectionComplete() {
			continue
		}
		choice := accepted.RouteModel.RouteModelIntent
		return &choice, nil
	}
	return nil, nil
}

// sourceCheckpointGeneration names the newest context checkpoint of the
// source at or before the branch point. Checkpoints belong to the checkpoint
// owner; see join_needs_conv_transcript.go.
func sourceCheckpointGeneration(ctx context.Context, source seam.OpaqueID, through int) (int, error) {
	return newestCheckpointGeneration(ctx, source, through)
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
func (s *Store) logBranchCreated(cmd seam.BranchConversationCommand, sourceHead seam.OpaqueID, result seam.ConversationMutation, route branchRoute, took time.Duration) {
	receipt := seam.ConversationBranchReceipt{}
	if result.Branch != nil {
		receipt = *result.Branch
	}
	attrs := []any{"module", "conversation", "receipt", true, "command_id", cmd.CommandID, "operation_id", result.OperationID,
		"source_conversation_id", cmd.ConversationID, "source_head_id", sourceHead, "through_generation", cmd.ThroughGeneration,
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
		s.log.Info("conversation.branch.checkpoint_not_inherited", "module", "conversation", "receipt", true, "effect", "the branch's first turn sends the whole copied history", "conversation_id", result.Conversation.ConversationID,
			"source_conversation_id", cmd.ConversationID, "source_checkpoint_generation", receipt.SourceCheckpointGeneration,
			"copied_bytes", receipt.CopiedBytes, "reason", "context checkpoints are bound to their creator operation in the source conversation; the branch's first turn sends the whole copied history")
	}
	if receipt.ModelChoiceSource == "none" {
		s.log.Info("conversation.branch.model_choice_missing", "module", "conversation", "receipt", true, "effect", "the branch uses the agent preference or principal default", "conversation_id", result.Conversation.ConversationID,
			"source_conversation_id", cmd.ConversationID, "reason", "the source has no saved model choice and no accepted turn with a complete route; the branch uses the agent preference or principal default")
	}
}
