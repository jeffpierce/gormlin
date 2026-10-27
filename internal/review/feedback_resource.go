package review

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// readFeedbackResource reads one request-changes resource under the book lock.
func (s *Store) readFeedbackResource(ctx context.Context, resourceID seam.OpaqueID) (FeedbackResource, error) {
	var out FeedbackResource
	err := s.book.with(func() (e error) {
		out, e = s.feedbackResourceLocked(ctx, resourceID)
		return
	})
	return out, err
}

// feedbackResourceLocked is readFeedbackResource for a caller already holding
// the book lock.
func (s *Store) feedbackResourceLocked(ctx context.Context, resourceID seam.OpaqueID) (FeedbackResource, error) {
	var out FeedbackResource
	a, err := s.book.actionByTask(string(resourceID))
	if err != nil {
		return out, err
	}
	row, err := s.book.proposal(a.ProposalID, "")
	if err != nil {
		return out, err
	}
	proposalState, proposalRevision := row.Proposal.State, row.Proposal.Revision
	if a.Action != "request_changes" || a.Task != string(resourceID) || a.Receipt == "" || len(a.Receipt) > 16<<20 {
		return out, errors.New("review: feedback resource action is invalid")
	}
	var command seam.ReviewCommand
	if json.Unmarshal([]byte(a.Request), &command) != nil || digest([]byte(a.Request)) != a.RequestDigest ||
		command.Action != a.Action || command.ProposalID != seam.OpaqueID(a.ProposalID) || command.CommandID == "" || command.CommandID != seam.OpaqueID(a.Command) || command.Feedback == "" {
		return out, errors.New("review: feedback command receipt is invalid")
	}
	if json.Unmarshal([]byte(a.Receipt), &out) != nil {
		return out, errors.New("review: feedback resource receipt is invalid")
	}
	if out.RunReviewSet != nil {
		return readRunFeedbackResource(ctx, resourceID, out, command, seam.OpaqueID(a.Principal), row.Proposal, a.State)
	}
	if out.Command != command || out.Producer.ResourceID != resourceID ||
		out.Producer.Kind != "review.feedback" || out.Producer.PrincipalID != seam.OpaqueID(a.Principal) || out.Identity.OperationID == "" ||
		out.Identity.ToolCallID == "" || out.Target.RunID == "" || out.Target.TaskID == "" || out.Target.AttemptID == "" ||
		out.Target.Child.ConversationID == "" || out.Target.Child.StandingAgentID == "" || out.RootIdentity.Origin.Kind != "work" ||
		out.RootIdentity.Origin.Work == nil || out.RootIdentity.Origin.Work.Producer.Kind != "dag.run" {
		return FeedbackResource{}, errors.New("review: feedback resource receipt is invalid")
	}
	var savedIdentity seam.DAGWorkerIdentity
	if json.Unmarshal(row.Identity, &savedIdentity) != nil || !reflect.DeepEqual(savedIdentity, out.Identity) ||
		out.Target.RunID != row.Proposal.RunID || out.Target.TaskID != row.Proposal.TaskID ||
		out.Target.AttemptID != row.Proposal.AttemptID || out.Target.PrincipalID != out.Producer.PrincipalID ||
		out.Target.Child.ConversationID != out.Producer.ConversationID || out.Target.Child.StandingAgentID != out.Producer.StandingAgentID ||
		out.Target.WorkOriginID == "" || out.Target.OperationID != seam.OpaqueID(row.OperationID) ||
		out.Command.Digest == "" || ((out.Binding.ModelBindingID == "") != (out.RouteModel != nil)) {
		return FeedbackResource{}, errors.New("review: feedback resource target is invalid")
	}
	if row.Proposal.Snapshot.Digest != out.Command.Digest ||
		out.Identity.OperationID != seam.OpaqueID(row.OperationID) || out.Identity.ToolCallID != row.ToolCallID {
		return FeedbackResource{}, errors.New("review: feedback source proposal is inconsistent")
	}
	settled := out.Delivery != (seam.ReviewFeedbackReceipt{})
	if a.State != "queued" || !((proposalState == "proposed" && proposalRevision == command.Revision && !settled) ||
		(proposalState == "changes_requested" && proposalRevision == command.Revision+1)) {
		return FeedbackResource{}, errors.New("review: feedback resource is not queued for this proposal revision")
	}
	if settled && (out.Delivery.WorkOriginID == "" || out.Delivery.OperationID == "" || out.Delivery.ReceiptID == "" ||
		out.Delivery.WakeSequence < 1 || out.Delivery.ExecutionState != "queued" || out.Delivery.ProviderOperationID != "") {
		return FeedbackResource{}, errors.New("review: feedback delivery receipt is incomplete")
	}
	binding, routeModel, err := joinWorkOriginSelection(ctx, out.Target.WorkOriginID)
	if err != nil {
		return FeedbackResource{}, err
	}
	if binding != out.Binding || !reflect.DeepEqual(routeModel, out.RouteModel) {
		return FeedbackResource{}, errors.New("review: feedback model selection differs from its proposing work")
	}
	return out, nil
}
