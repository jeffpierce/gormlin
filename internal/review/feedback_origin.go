package review

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type reviewOriginQualifier interface {
	QualifyReviewOrigin(context.Context, seam.DAGWorkerIdentity) (seam.DAGWorkerTarget, error)
}

// feedbackResourceID finds the retained request-changes resource whose
// delivered inbox item this worker identity is executing. The delivery receipt
// the resource already retains names the shared operation and the work origin.
func (s *Store) feedbackResourceID(_ context.Context, id seam.DAGWorkerIdentity, selectedItem seam.OpaqueID) (seam.OpaqueID, error) {
	if id.Origin.Work != nil && id.Origin.Work.Producer.Kind == "review.feedback" {
		return id.Origin.Work.Producer.ResourceID, nil
	}
	var matches []seam.OpaqueID
	err := s.book.with(func() error {
		for _, a := range s.book.actions {
			if a.Action != "request_changes" {
				continue
			}
			var resource FeedbackResource
			if json.Unmarshal([]byte(a.Receipt), &resource) != nil || resource.Delivery.WorkOriginID == "" {
				continue
			}
			if (selectedItem == "" && resource.Delivery.OperationID != id.OperationID) || resource.Producer.ConversationID != id.Origin.ConversationID ||
				(selectedItem != "" && resource.Delivery.WorkOriginID != selectedItem) {
				continue
			}
			matches = append(matches, seam.OpaqueID(a.Task))
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if len(matches) == 0 {
		return "", errNotFound
	}
	if len(matches) > 1 {
		return "", errors.New("review: shared inbox operation contains multiple feedback items; supply feedback_item_id")
	}
	return matches[0], nil
}

func (s *Store) isFeedbackOrigin(ctx context.Context, id seam.DAGWorkerIdentity, selectedItem seam.OpaqueID) (bool, error) {
	_, err := s.feedbackResourceID(ctx, id, selectedItem)
	if errors.Is(err, errNotFound) {
		return false, nil
	}
	return err == nil, err
}

func (s *Store) qualifyPublication(ctx context.Context, id seam.DAGWorkerIdentity, selectedItem seam.OpaqueID) (seam.DAGWorkerTarget, seam.OpaqueID, error) {
	if selectedItem != "" {
		return s.qualifyReviewOriginForItem(ctx, id, selectedItem)
	}
	isFeedback, err := s.isFeedbackOrigin(ctx, id, selectedItem)
	if err != nil {
		return seam.DAGWorkerTarget{}, "", err
	}
	if isFeedback {
		return s.qualifyReviewOriginForItem(ctx, id, selectedItem)
	}
	target, err := s.qualifyDAGOrigin(ctx, id, false)
	return target, "", err
}

func (s *Store) rootReviewIdentity(ctx context.Context, id seam.DAGWorkerIdentity) (seam.DAGWorkerIdentity, error) {
	resourceID, err := s.feedbackResourceID(ctx, id, "")
	if err != nil {
		if !errors.Is(err, errNotFound) {
			return seam.DAGWorkerIdentity{}, err
		}
		return restoreWorkerEndpoint(ctx, id)
	}
	resource, err := s.readFeedbackResource(ctx, resourceID)
	if err != nil {
		return seam.DAGWorkerIdentity{}, err
	}
	root := resource.RootIdentity
	if root.Origin.Kind != "work" || root.Origin.Work == nil || root.Origin.Work.Producer.Kind != "dag.run" {
		return seam.DAGWorkerIdentity{}, errors.New("review: feedback root is not an accepted DAG origin")
	}
	return restoreWorkerEndpoint(ctx, root)
}

func restoreWorkerEndpoint(ctx context.Context, id seam.DAGWorkerIdentity) (seam.DAGWorkerIdentity, error) {
	if id.OperationID == "" || id.Origin.Kind != "work" || id.Origin.Work == nil {
		return seam.DAGWorkerIdentity{}, errors.New("review: retained worker endpoint identity is unavailable")
	}
	_, savedOrigin, savedEndpoint, err := joinDispatchEvidence(ctx, id.OperationID)
	if isProcessMiss(err) {
		// The endpoint is process memory; the DAG record qualifies the identity
		// without it once the accepting process is gone.
		return id, nil
	}
	if err != nil {
		return seam.DAGWorkerIdentity{}, err
	}
	if savedOrigin == nil || savedOrigin.Work == nil {
		return seam.DAGWorkerIdentity{}, errors.New("review: retained worker endpoint evidence is invalid")
	}
	id.Origin.Endpoint = savedEndpoint
	return id, nil
}

func (s *Store) qualifyReviewOrigin(ctx context.Context, id seam.DAGWorkerIdentity) (seam.DAGWorkerTarget, seam.OpaqueID, error) {
	return s.qualifyReviewOriginForItem(ctx, id, "")
}

func (s *Store) qualifyReviewOriginForItem(ctx context.Context, id seam.DAGWorkerIdentity, selectedItem seam.OpaqueID) (seam.DAGWorkerTarget, seam.OpaqueID, error) {
	var target seam.DAGWorkerTarget
	if s == nil || s.book == nil {
		return target, "", errors.New("review: missing origin authority")
	}
	resourceID, err := s.feedbackResourceID(ctx, id, selectedItem)
	if err != nil {
		if errors.Is(err, errNotFound) && selectedItem == "" {
			id, err = restoreWorkerEndpoint(ctx, id)
			if err != nil {
				return target, "", err
			}
			target, err = s.qualifyDAGOrigin(ctx, id, true)
			return target, "", err
		}
		return target, "", err
	}
	resource, err := s.readFeedbackResource(ctx, resourceID)
	if err != nil {
		return target, "", err
	}
	if resource.Delivery.ExecutionState == "interrupted" {
		return target, "", errors.New("review: interrupted feedback cannot authorize a new publication; request changes again")
	}
	if resource.Worktree != nil {
		target, err = s.qualifyWorktreeFeedback(ctx, resource)
		if err != nil {
			return target, "", err
		}
		if id.StandingAgentID != target.StandingAgentID || id.Origin.ConversationID != target.Child.ConversationID {
			return target, "", errors.New("review: worktree feedback caller differs from its retained conversation")
		}
		return qualifyFeedbackAcceptance(ctx, s, id, selectedItem, resource, target)
	}
	root := resource.RootIdentity
	if root.Origin.Kind != "work" || root.Origin.Work == nil || root.Origin.Work.Producer.Kind != "dag.run" {
		return target, "", errors.New("review: feedback root is not an accepted DAG origin")
	}
	root, err = restoreWorkerEndpoint(ctx, root)
	if err != nil {
		return target, "", err
	}
	target, err = s.qualifyDAGOrigin(ctx, root, true)
	if err != nil {
		return target, "", err
	}
	if resource.Target.RunID != target.RunID || resource.Target.TaskID != target.TaskID || resource.Target.AttemptID != target.AttemptID ||
		resource.Producer.ConversationID != target.Child.ConversationID ||
		resource.Producer.StandingAgentID != target.Child.StandingAgentID ||
		id.Origin.ConversationID != target.Child.ConversationID || id.StandingAgentID != target.StandingAgentID {
		return target, "", errors.New("review: feedback continuation no longer matches its proposing work")
	}
	var parentState string
	if err = s.book.with(func() error {
		parent, e := s.book.proposal(string(resource.Command.ProposalID), string(target.PrincipalID))
		if e != nil {
			return e
		}
		parentState = parent.Proposal.State
		return nil
	}); err != nil {
		return target, "", err
	}
	if parentState != "changes_requested" {
		return target, "", errors.New("review: feedback proposal has no retained request for changes")
	}
	if !s.operationLive(ctx, id.OperationID) {
		// The feedback turn's acceptance and inbox item were process memory. The
		// retained resource and the DAG record above already prove this proposal's
		// lineage; the live acceptance proof applies only to a turn in flight.
		return target, resource.Command.ProposalID, nil
	}
	return qualifyFeedbackAcceptance(ctx, s, id, selectedItem, resource, target)
}

func qualifyFeedbackAcceptance(ctx context.Context, store *Store, id seam.DAGWorkerIdentity, selectedItem seam.OpaqueID, resource FeedbackResource, target seam.DAGWorkerTarget) (seam.DAGWorkerTarget, seam.OpaqueID, error) {
	fail := func() (seam.DAGWorkerTarget, seam.OpaqueID, error) {
		return target, "", errors.New("review: feedback acceptance does not match its retained inbox item and shared operation")
	}
	if store == nil || store.conversations == nil || resource.Delivery.WorkOriginID == "" || id.OperationID == "" {
		return fail()
	}
	if err := verifyCurrentReviewExecution(ctx, id, target); err != nil {
		return fail()
	}
	producer, err := store.conversations.NewWorkProducer(ctx, resource.Producer, func(vctx context.Context, got seam.WorkProducerIdentity, revision int64) error {
		if got != resource.Producer || revision != 1 {
			return errors.New("review: feedback producer identity changed")
		}
		return nil
	})
	if err != nil {
		return target, "", err
	}
	delivery, err := store.conversations.ReadInboxWake(ctx, producer, resource.Delivery.WorkOriginID)
	if err != nil {
		return target, "", err
	}
	if delivery.Item.ItemID != resource.Delivery.WorkOriginID || delivery.Item.ConversationID != target.Child.ConversationID ||
		delivery.Item.Origin != "operator" || delivery.Item.SourceRef != seam.InboxSourceReviewFeedback ||
		delivery.Item.OperationID != id.OperationID || delivery.Accepted == nil {
		return fail()
	}
	if selectedItem != "" && selectedItem != delivery.Item.ItemID {
		return fail()
	}
	accepted := delivery.Accepted
	if accepted.OperationID != id.OperationID || accepted.State != seam.AcceptanceAccepted || accepted.ConversationID != target.Child.ConversationID ||
		accepted.StandingAgentID != target.Child.StandingAgentID {
		return fail()
	}
	revision, err := strconv.ParseUint(accepted.ConfigRevision.String(), 10, 64)
	if err != nil || revision == 0 || accepted.ExpectedConversationGeneration < 0 || accepted.ConversationHeadID == "" {
		return fail()
	}
	if delivery.Result != nil && (delivery.Result.OperationID != accepted.OperationID ||
		delivery.Result.ConversationID != accepted.ConversationID || delivery.Result.StandingAgentID != accepted.StandingAgentID) {
		return fail()
	}
	target.WorkOriginID = resource.Delivery.WorkOriginID
	target.InvocationID = ""
	target.OperationID = accepted.OperationID
	target.ConfigRevision = revision
	target.Child = seam.ConversationCoordinate{ConversationID: accepted.ConversationID, StandingAgentID: accepted.StandingAgentID,
		HeadID: accepted.ConversationHeadID, Generation: accepted.ExpectedConversationGeneration}
	return target, resource.Command.ProposalID, nil
}
