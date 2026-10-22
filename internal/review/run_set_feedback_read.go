package review

import (
	"context"
	"errors"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func readRunFeedbackResource(ctx context.Context, q feedbackQuery, resourceID seam.OpaqueID, resource FeedbackResource, command seam.ReviewCommand, principal, runID seam.OpaqueID, proposalRaw, proposalState string, revision int64, state string) (FeedbackResource, error) {
	fail := func() (FeedbackResource, error) {
		return FeedbackResource{}, errors.New("review: run feedback resource differs from its actual operator review source")
	}
	proposal, err := decodeProposal(proposalRaw)
	if err != nil {
		return FeedbackResource{}, err
	}
	if proposal.RunSet == nil || proposal.Origin == nil || proposal.Origin.RunReviewSet == nil || resource.Command != command ||
		proposal.RunID != runID || proposal.ID != command.ProposalID || proposal.reviewDigest() != command.Digest ||
		resource.RunReviewSet.SourceSet != proposal.RunSet.Source.Reference || resource.RunReviewSet.Parent != proposal.RunSet.Source.Parent ||
		proposal.Origin.RunReviewSet.Operator.PrincipalID != principal || resource.Binding != proposal.RunSet.Source.Binding ||
		!reflect.DeepEqual(resource.RouteModel, proposal.RunSet.Source.RouteModel) ||
		!reflect.DeepEqual(resource.Identity, seam.DAGWorkerIdentity{}) || !reflect.DeepEqual(resource.RootIdentity, seam.DAGWorkerIdentity{}) ||
		!reflect.DeepEqual(resource.Target, seam.DAGWorkerTarget{}) {
		return fail()
	}
	destination := resource.RunReviewSet.Destination
	if resource.Producer.Kind != "review.feedback" || resource.Producer.ResourceID != resourceID || resource.Producer.PrincipalID != principal ||
		resource.Producer.ConversationID != destination.ConversationID || resource.Producer.StandingAgentID != destination.StandingAgentID ||
		destination.StandingAgentID != resource.RunReviewSet.Parent.StandingAgentID {
		return fail()
	}
	var retained int
	if err = q.QueryRow(ctx, `SELECT count(*) FROM conversation_heads h JOIN conversations c ON c.conversation_id=h.conversation_id
	 WHERE h.conversation_id=? AND h.head_id=? AND h.generation=? AND c.standing_agent_id=?`,
		destination.ConversationID, destination.HeadID, destination.Generation, destination.StandingAgentID).Scan(&retained); err != nil {
		return FeedbackResource{}, err
	}
	if retained != 1 {
		return fail()
	}
	settled := resource.Delivery != (seam.ReviewFeedbackReceipt{})
	if state != "queued" || !((proposalState == "proposed" && revision == command.Revision && !settled) ||
		(proposalState == "changes_requested" && revision == command.Revision+1)) {
		return fail()
	}
	if settled && (resource.Delivery.WorkOriginID == "" || resource.Delivery.OperationID == "" || resource.Delivery.ReceiptID == "" ||
		resource.Delivery.WakeSequence < 1 || resource.Delivery.ExecutionState != "queued" || resource.Delivery.ProviderOperationID != "") {
		return fail()
	}
	return resource, nil
}
