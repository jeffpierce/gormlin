package review

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type RunFeedbackSource struct {
	SourceSet   seam.RunReviewSetRef        `json:"source_set"`
	Parent      seam.ConversationCoordinate `json:"parent"`
	Destination seam.ConversationCoordinate `json:"destination"`
}

// Aggregate resources omit worker identity fields entirely. Existing worker
// resource JSON keeps its exact field names/order and absent aggregate field.
func (r FeedbackResource) MarshalJSON() ([]byte, error) {
	if r.RunReviewSet == nil {
		type legacy FeedbackResource
		return json.Marshal(legacy(r))
	}
	return json.Marshal(struct {
		Command      seam.ReviewCommand         `json:"command"`
		RunReviewSet *RunFeedbackSource         `json:"run_review_set"`
		Binding      seam.WorkBindingIntent     `json:"binding"`
		RouteModel   *seam.RouteModelCoordinate `json:"route_model,omitempty"`
		Producer     seam.WorkProducerIdentity  `json:"producer"`
		Delivery     seam.ReviewFeedbackReceipt `json:"delivery"`
	}{r.Command, r.RunReviewSet, r.Binding, r.RouteModel, r.Producer, r.Delivery})
}

func runFeedbackContent(resource FeedbackResource) seam.Content {
	if resource.RunReviewSet == nil {
		return reviewFeedbackContent(resource.Command)
	}
	raw, _ := json.Marshal(struct {
		SchemaVersion  string               `json:"schema_version"`
		ReviewID       seam.OpaqueID        `json:"review_id"`
		ReviewRevision int64                `json:"review_revision"`
		ReviewDigest   string               `json:"review_digest"`
		SourceSet      seam.RunReviewSetRef `json:"source_set"`
		Feedback       string               `json:"feedback"`
	}{"gormlin.review.run-feedback-input.v1", resource.Command.ProposalID, resource.Command.Revision,
		resource.Command.Digest, resource.RunReviewSet.SourceSet, resource.Command.Feedback})
	return seam.TextContent(string(raw))
}

func (a *FeedbackAuthority) requestRunChanges(ctx context.Context, endpoint seam.SurfaceEndpoint, command seam.ReviewCommand, raw []byte, requestDigest string, configRevision uint64) (seam.ReviewActionReceipt, error) {
	target, err := a.store.proposedTarget(ctx, endpoint, command)
	if err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	proposal := target.Proposal
	if proposal.RunSet == nil {
		return seam.ReviewActionReceipt{}, errors.New("review: run feedback has no aggregate source")
	}
	source := proposal.RunSet.Source
	destination, err := a.conversations.ResolveInboxDestinationTx(ctx, nil, source.Parent)
	if err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	task := seam.NewOpaqueID()
	identity := seam.WorkProducerIdentity{Kind: "review.feedback", ResourceID: task, PrincipalID: endpoint.PrincipalID,
		StandingAgentID: destination.StandingAgentID, ConversationID: destination.ConversationID}
	resource := FeedbackResource{Command: command, RunReviewSet: &RunFeedbackSource{SourceSet: source.Reference, Parent: source.Parent, Destination: destination},
		Binding: source.Binding, RouteModel: source.RouteModel, Producer: identity}
	undo, replay, replayed, err := a.retainFeedbackRequest(endpoint, command, raw, requestDigest, task, resource)
	if replayed || err != nil {
		return replay, err
	}
	producer, err := a.runFeedbackProducer(a.lifetime, identity)
	if err != nil {
		undo()
		return seam.ReviewActionReceipt{}, err
	}
	wake, err := a.conversations.AdmitInboxWakeTx(ctx, nil, producer, seam.WakeCreateCommand{CommandID: command.CommandID, ProducerRevision: 1,
		InboxOrigin: "operator", InboxSourceRef: "review feedback", Source: destination, Destination: destination,
		Binding: source.Binding, RouteModel: source.RouteModel, ExpectedConfigRevision: configRevision, Input: runFeedbackContent(resource)})
	if err != nil {
		undo()
		return seam.ReviewActionReceipt{}, err
	}
	resource.Delivery = seam.ReviewFeedbackReceipt{WorkOriginID: wake.WorkOriginID, OperationID: wake.OperationID, ReceiptID: wake.ReceiptID,
		WakeSequence: wake.WakeSequence, ExecutionState: "queued"}
	if err = a.settleFeedbackDelivery(task, resource); err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	a.store.log.Info("run review feedback queued", "module", "review", "receipt", true, "proposal_id", proposal.ID, "run_id", proposal.RunID,
		"source_set_id", source.Reference.SourceSetID, "task_id", task, "work_origin_id", wake.WorkOriginID, "conversation_id", destination.ConversationID)
	return seam.ReviewActionReceipt{TaskID: task, CommandID: command.CommandID, ProposalID: command.ProposalID, Action: command.Action, State: "queued", Feedback: &resource.Delivery}, nil
}

func (a *FeedbackAuthority) runFeedbackProducer(lifetime context.Context, identity seam.WorkProducerIdentity) (*conversation.WorkProducer, error) {
	return a.conversations.NewWorkProducer(lifetime, identity, func(ctx context.Context, _ *ledger.WriteTx, got seam.WorkProducerIdentity, revision int64) error {
		resource, err := a.store.readFeedbackResource(ctx, identity.ResourceID)
		if err != nil {
			return err
		}
		if resource.RunReviewSet == nil || resource.Producer != identity || got != identity || revision != 1 {
			return errors.New("review: run feedback resource identity changed")
		}
		return nil
	})
}
