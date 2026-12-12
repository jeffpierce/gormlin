package review

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type worktreeFeedbackSource interface {
	WorktreeFeedbackSource(context.Context, seam.OpaqueID, seam.OpaqueID, seam.OpaqueID) (seam.DAGWorkerTarget, seam.WorkBindingIntent, *seam.RouteModelCoordinate, error)
}

func (s *Store) qualifyWorktreeFeedback(ctx context.Context, resource FeedbackResource) (seam.DAGWorkerTarget, error) {
	source, ok := s.worktrees.(worktreeFeedbackSource)
	if !ok {
		return seam.DAGWorkerTarget{}, errors.New("review: retained worktree feedback source unavailable")
	}
	t := resource.Target
	target, binding, model, err := source.WorktreeFeedbackSource(ctx, t.RunID, t.TaskID, t.AttemptID)
	if err != nil {
		return target, err
	}
	origin, err := s.worktrees.WorktreeOf(t.RunID, t.TaskID, t.AttemptID)
	if err != nil {
		return target, err
	}
	if target != t || origin == nil || resource.Worktree == nil || *origin != *resource.Worktree || binding != resource.Binding || !reflect.DeepEqual(model, resource.RouteModel) {
		return target, errors.New("review: retained worktree feedback ownership or selection changed")
	}
	if s.conversations == nil {
		return target, errors.New("review: worktree conversation authority unavailable")
	}
	workspace, err := s.conversations.ReadConversationWorkspace(ctx, target.Child.ConversationID)
	if err != nil {
		return target, err
	}
	selected, err := os.Stat(workspace.Path)
	if err != nil {
		return target, fmt.Errorf("review: feedback conversation workspace unavailable: %w", err)
	}
	owned, err := os.Stat(origin.Path)
	if err != nil {
		return target, fmt.Errorf("review: feedback task worktree unavailable: %w", err)
	}
	if !os.SameFile(selected, owned) {
		return target, errors.New("review: feedback conversation no longer selects the task worktree")
	}
	return target, nil
}

func (a *FeedbackAuthority) requestWorktreeChanges(ctx context.Context, endpoint seam.SurfaceEndpoint, command seam.ReviewCommand, raw []byte, row proposalRow, revision uint64) (seam.ReviewActionReceipt, error) {
	p := row.Proposal
	if err := p.checkWorktreeCurrent(ctx); err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	if p.State != "proposed" || p.Revision != command.Revision || p.reviewDigest() != command.Digest {
		return seam.ReviewActionReceipt{}, errors.New("review: request-changes target is stale or no longer proposed")
	}
	source, ok := a.store.worktrees.(worktreeFeedbackSource)
	if !ok {
		return seam.ReviewActionReceipt{}, errors.New("review: retained worktree feedback source unavailable")
	}
	target, binding, model, err := source.WorktreeFeedbackSource(ctx, p.RunID, p.TaskID, p.AttemptID)
	if err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	if target.PrincipalID != endpoint.PrincipalID || target.StandingAgentID != p.StandingAgentID {
		return seam.ReviewActionReceipt{}, errors.New("review: worktree feedback principal or agent changed")
	}
	current, err := a.conversations.ReadConversationCoordinate(ctx, target.Child.ConversationID)
	if err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	if current.StandingAgentID != target.Child.StandingAgentID {
		return seam.ReviewActionReceipt{}, errors.New("review: worktree feedback conversation changed")
	}
	task := seam.NewOpaqueID()
	identity := seam.WorkProducerIdentity{Kind: "review.feedback", ResourceID: task, PrincipalID: target.PrincipalID, StandingAgentID: current.StandingAgentID, ConversationID: current.ConversationID}
	resource := FeedbackResource{Worktree: p.Worktree, Command: command, Target: target, Binding: binding, RouteModel: model, Producer: identity}
	if _, err = a.store.qualifyWorktreeFeedback(ctx, resource); err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	undo, replay, replayed, err := a.retainFeedbackRequest(endpoint, command, raw, task, resource)
	if replayed || err != nil {
		return replay, err
	}
	producer, err := a.worktreeFeedbackProducer(a.lifetime, identity)
	if err != nil {
		undo()
		return seam.ReviewActionReceipt{}, err
	}
	// The old wake registry is process-only. Retained lineage is proved above
	// and carried by the new operator message's upstream task coordinate.
	input := reviewFeedbackContent(command)
	input.Blocks[0].Text += fmt.Sprintf("\n\nRevise the task worktree at %s on branch %s. Publish the full replacement changeset with feedback_item_id from this inbox item.", p.Worktree.Path, p.Worktree.Branch)
	wake, err := a.conversations.AdmitInboxWake(ctx, producer, seam.WakeCreateCommand{CommandID: command.CommandID, ProducerRevision: 1, InboxOrigin: "operator", InboxSourceRef: seam.InboxSourceReviewFeedback, Source: current, Destination: current, Binding: binding, RouteModel: model, ExpectedConfigRevision: revision, Upstream: &seam.UpstreamWorkCoordinate{RunID: p.RunID, TaskID: p.TaskID, AttemptID: p.AttemptID}, Input: input})
	if err != nil {
		undo()
		return seam.ReviewActionReceipt{}, err
	}
	resource.Delivery = seam.ReviewFeedbackReceipt{WorkOriginID: wake.WorkOriginID, OperationID: wake.OperationID, ReceiptID: wake.ReceiptID, WakeSequence: wake.WakeSequence, ExecutionState: "queued"}
	if err = a.settleFeedbackDelivery(task, resource); err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	a.store.log.InfoContext(ctx, "review worktree feedback queued", "module", "review", "proposal_id", p.ID, "task_id", task, "attempt_id", p.AttemptID, "work_origin_id", wake.WorkOriginID, "conversation_id", current.ConversationID)
	return seam.ReviewActionReceipt{TaskID: task, CommandID: command.CommandID, ProposalID: p.ID, Action: command.Action, State: "queued", Feedback: &resource.Delivery}, nil
}

func (a *FeedbackAuthority) worktreeFeedbackProducer(ctx context.Context, identity seam.WorkProducerIdentity) (*conversation.WorkProducer, error) {
	return a.conversations.NewWorkProducer(ctx, identity, func(ctx context.Context, got seam.WorkProducerIdentity, revision int64) error {
		if got != identity || revision != 1 {
			return errors.New("review: worktree feedback producer changed")
		}
		resource, err := a.store.readFeedbackResource(ctx, identity.ResourceID)
		if err != nil {
			return err
		}
		if resource.Producer != identity || resource.Worktree == nil || resource.Delivery.ExecutionState == "interrupted" {
			return errors.New("review: worktree feedback resource unavailable")
		}
		_, err = a.store.qualifyWorktreeFeedback(ctx, resource)
		return err
	})
}

func readWorktreeFeedbackResource(id seam.OpaqueID, resource FeedbackResource, command seam.ReviewCommand, row *proposalRow, state string) (FeedbackResource, error) {
	p := row.Proposal
	if resource.Command != command || p.Worktree == nil || *p.Worktree != *resource.Worktree || resource.Target.RunID != p.RunID || resource.Target.TaskID != p.TaskID || resource.Target.AttemptID != p.AttemptID || resource.Producer.ResourceID != id || resource.Producer.Kind != "review.feedback" || resource.Producer.PrincipalID != seam.OpaqueID(row.Principal) || resource.Producer.ConversationID != resource.Target.Child.ConversationID || resource.Producer.StandingAgentID != resource.Target.Child.StandingAgentID || state != "queued" || p.State != "changes_requested" || p.Revision != command.Revision+1 {
		return FeedbackResource{}, errors.New("review: worktree feedback resource no longer matches its proposal")
	}
	return resource, nil
}
