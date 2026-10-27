package review

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Project the feedback item's actual shared inbox operation without copying
// provider or response bodies into the review receipt.
func (a *FeedbackAuthority) observeExecutionTx(ctx context.Context, _ *ledger.ReadTx, resource FeedbackResource) (seam.ReviewFeedbackReceipt, error) {
	out := resource.Delivery
	if a == nil || a.conversations == nil || out.WorkOriginID == "" {
		return out, errors.New("review: feedback inbox observation is unavailable")
	}
	producer, _, err := a.producerForResource(a.lifetime, resource)
	if err != nil {
		return out, err
	}
	delivery, err := a.conversations.ReadInboxWakeTx(ctx, nil, producer, out.WorkOriginID)
	if err != nil {
		return out, err
	}
	if err = qualifyFeedbackInboxItem(resource, delivery); err != nil {
		return out, err
	}
	out.ExecutionStage, out.ExecutionState = "queued", "queued"
	out.ExecutionDetail = "Feedback is queued in the shared conversation inbox; no shared operation acceptance is observed yet."
	if delivery.Accepted == nil && (delivery.Item.State == "removed" || delivery.Item.State == "failed") {
		out.ExecutionStage, out.ExecutionState = "delivery", delivery.Item.State
		out.ExecutionCode, out.ExecutionDetail = delivery.Item.Cause, "The feedback item did not enter a shared accepted operation."
		return out, nil
	}
	if accepted := delivery.Accepted; accepted != nil {
		expectedConversation := resource.Producer.ConversationID
		if resource.RunReviewSet != nil {
			expectedConversation = delivery.Item.ConversationID // Qualified canonical inbox/rollover read.
		}
		if accepted.State != seam.AcceptanceAccepted || accepted.OperationID == "" || accepted.ConversationID != expectedConversation || accepted.StandingAgentID != resource.Producer.StandingAgentID {
			return out, errors.New("review: feedback shared acceptance identity is invalid")
		}
		out.ProviderOperationID = accepted.OperationID
		out.ExecutionStage, out.ExecutionState = "dispatch", "accepted"
		out.ExecutionDetail = "Feedback was included in this accepted shared conversation operation; its canonical result is not observed yet."
		if result := delivery.Result; result != nil {
			if result.OperationID != accepted.OperationID || result.ReceiptID == "" || result.ReceiptID != accepted.ReceiptID || result.ConversationID != accepted.ConversationID || result.StandingAgentID != accepted.StandingAgentID {
				return out, errors.New("review: feedback shared result identity is invalid")
			}
			out.ExecutionStage, out.ExecutionState = "result", string(result.Outcome)
			out.OutcomeReceiptID = result.ReceiptID
			out.ExecutionDetail = "The shared conversation operation's canonical result and receipt have been observed."
			if result.Error != nil {
				out.ExecutionCode, out.ExecutionDetail = string(result.Error.Code), result.Error.Message
			}
		}
	}
	return out, nil
}

func qualifyFeedbackInboxItem(resource FeedbackResource, delivery seam.InboxDelivery) error {
	wrongConversation := delivery.Item.ConversationID != resource.Producer.ConversationID && resource.RunReviewSet == nil
	if delivery.Item.ItemID != resource.Delivery.WorkOriginID || wrongConversation || delivery.Item.Origin != "operator" || delivery.Item.SourceRef != "review feedback" ||
		(!reflect.DeepEqual(delivery.Item.Content, runFeedbackContent(resource)) && delivery.Item.EditedBy != resource.Producer.PrincipalID) {
		return fmt.Errorf("review: feedback inbox item differs from its source receipt")
	}
	return nil
}

func reviewFeedbackContent(command seam.ReviewCommand) seam.Content {
	return seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText,
		Text: fmt.Sprintf("Review feedback for proposal %s at digest %s:\n\n%s", command.ProposalID, command.Digest, command.Feedback)}}}
}
