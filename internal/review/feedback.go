package review

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const maxFeedbackBytes = 64 << 10

type FeedbackResource struct {
	RunReviewSet *RunFeedbackSource         `json:"run_review_set,omitempty"`
	Command      seam.ReviewCommand         `json:"command"`
	Identity     seam.DAGWorkerIdentity     `json:"identity"`
	RootIdentity seam.DAGWorkerIdentity     `json:"root_identity"`
	Target       seam.DAGWorkerTarget       `json:"target"`
	Binding      seam.WorkBindingIntent     `json:"binding"`
	RouteModel   *seam.RouteModelCoordinate `json:"route_model,omitempty"`
	Producer     seam.WorkProducerIdentity  `json:"producer"`
	Delivery     seam.ReviewFeedbackReceipt `json:"delivery"`
}

type FeedbackAuthority struct {
	store         *Store
	conversations *conversation.Store
	readConfig    func(context.Context) (config.Snapshot, error)
	lifetime      context.Context
}

func NewFeedbackAuthority(store *Store, conversations *conversation.Store,
	readConfig func(context.Context) (config.Snapshot, error), lifetime context.Context) *FeedbackAuthority {
	if store == nil || conversations == nil || readConfig == nil || lifetime == nil {
		return nil
	}
	return &FeedbackAuthority{store: store, conversations: conversations, readConfig: readConfig, lifetime: lifetime}
}

func (a *FeedbackAuthority) RequestChanges(ctx context.Context, endpoint seam.SurfaceEndpoint, command seam.ReviewCommand) (seam.ReviewActionReceipt, error) {
	if a == nil || a.store == nil || a.store.book == nil || a.conversations == nil || a.lifetime == nil || a.lifetime.Err() != nil {
		return seam.ReviewActionReceipt{}, errors.New("review: feedback authority unavailable")
	}
	if command.Action != "request_changes" || command.CommandID == "" || command.ProposalID == "" ||
		command.Revision < 1 || command.Digest == "" || command.Path != "" || command.LocationID != "" ||
		strings.TrimSpace(command.Feedback) == "" || !utf8.ValidString(command.Feedback) || len(command.Feedback) > maxFeedbackBytes {
		return seam.ReviewActionReceipt{}, invalidFeedbackCommand()
	}
	raw, err := json.Marshal(command)
	if err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	requestDigest := digest(raw)
	// A failed configuration refresh must not prevent replay of an already
	// retained command.
	snapshot, configErr := a.readConfig(ctx)
	if err = a.store.endpoints.ValidateEndpointTx(ctx, nil, endpoint); err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	var replay seam.ReviewActionReceipt
	var replayed bool
	var row proposalRow
	err = a.store.book.with(func() error {
		if saved := a.store.book.actionByCommand(string(endpoint.PrincipalID), string(command.CommandID)); saved != nil {
			if saved.RequestDigest != requestDigest {
				return errors.New("review: changed same-command replay")
			}
			replayed = true
			var e error
			replay, e = a.replayFeedbackLocked(ctx, saved.Task, command, saved.State)
			return e
		}
		if configErr != nil {
			return configErr
		}
		found, e := a.store.book.proposal(string(command.ProposalID), string(endpoint.PrincipalID))
		if e != nil {
			return e
		}
		row = *found
		return nil
	})
	if replayed || err != nil {
		return replay, err
	}
	if row.OriginKind == "run_review_set" {
		return a.requestRunChanges(ctx, endpoint, command, raw, requestDigest, snapshot.Revision)
	}
	proposal := row.Proposal
	identity, err := a.store.book.identity(&row)
	if err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	if proposal.Revision != command.Revision || proposal.Snapshot.Digest != command.Digest ||
		proposal.State != "proposed" || identity.OperationID == "" || identity.ToolCallID == "" {
		return seam.ReviewActionReceipt{}, errors.New("review: request-changes target is stale or no longer proposed")
	}
	target, _, err := a.store.qualifyReviewOriginTx(ctx, nil, identity)
	if err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	if target.AttemptID != proposal.AttemptID || target.RunID != proposal.RunID || target.TaskID != proposal.TaskID || target.PrincipalID != endpoint.PrincipalID || target.Child.ConversationID == "" {
		return seam.ReviewActionReceipt{}, errors.New("review: proposing work no longer matches the retained proposal")
	}
	root, err := a.store.rootReviewIdentityTx(ctx, nil, identity)
	if err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	binding, routeModel, err := joinWorkOriginSelection(ctx, target.WorkOriginID)
	if err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	if (binding.ModelBindingID == "") == (routeModel == nil) {
		return seam.ReviewActionReceipt{}, errors.New("review: proposing model selection is unavailable")
	}
	current, err := a.conversations.ReadConversationCoordinateTx(ctx, nil, target.Child.ConversationID)
	if err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	if current.StandingAgentID != target.Child.StandingAgentID {
		return seam.ReviewActionReceipt{}, errors.New("review: proposing conversation identity changed")
	}

	task := seam.NewOpaqueID()
	producerIdentity := seam.WorkProducerIdentity{Kind: "review.feedback", ResourceID: task, PrincipalID: target.PrincipalID, StandingAgentID: target.Child.StandingAgentID, ConversationID: target.Child.ConversationID}
	resource := FeedbackResource{Command: command, Identity: identity, RootIdentity: root, Target: target, Binding: binding, RouteModel: routeModel, Producer: producerIdentity}
	undo, replay, replayed, err := a.retainFeedbackRequest(endpoint, command, raw, requestDigest, task, resource)
	if replayed || err != nil {
		return replay, err
	}
	producer, err := a.openProducerInTx(ctx, task, producerIdentity)
	if err != nil {
		undo()
		return seam.ReviewActionReceipt{}, err
	}
	input := seam.WakeCreateCommand{CommandID: command.CommandID, ProducerRevision: 1, InboxOrigin: "operator", InboxSourceRef: "review feedback", ParentWorkOriginID: &target.WorkOriginID, Source: current, Destination: current, Binding: binding, RouteModel: routeModel, ExpectedConfigRevision: snapshot.Revision,
		Input: reviewFeedbackContent(command)}
	wake, err := a.conversations.AdmitInboxWakeTx(ctx, nil, producer, input)
	if err != nil {
		undo()
		return seam.ReviewActionReceipt{}, fmt.Errorf("review: admit feedback wake: %w", err)
	}
	resource.Delivery = seam.ReviewFeedbackReceipt{WorkOriginID: wake.WorkOriginID, OperationID: wake.OperationID, ReceiptID: wake.ReceiptID, WakeSequence: wake.WakeSequence, ExecutionState: "queued"}
	if err = a.settleFeedbackDelivery(task, resource); err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	a.store.log.Info("review feedback queued", "module", "review", "receipt", true,
		"command_id", command.CommandID, "proposal_id", command.ProposalID, "task_id", task,
		"work_origin_id", wake.WorkOriginID, "operation_id", wake.OperationID, "receipt_id", wake.ReceiptID,
		"conversation_id", current.ConversationID, "generation", current.Generation,
		"wake_sequence", wake.WakeSequence, "config_revision", snapshot.Revision)
	return seam.ReviewActionReceipt{TaskID: task, CommandID: command.CommandID, ProposalID: command.ProposalID, Action: command.Action, State: "queued", Feedback: &resource.Delivery}, nil
}

func invalidFeedbackCommand() error {
	return seam.TypedError{Code: seam.Code("ERR-REVIEW-INVALID"), Phase: seam.PhaseValidation,
		Retryability: seam.RetryNever, Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone,
		Presentation: seam.PresentationUserAction, Message: "The review request-changes command is invalid."}
}

func (a *FeedbackAuthority) replayFeedbackLocked(ctx context.Context, task string, command seam.ReviewCommand, state string) (seam.ReviewActionReceipt, error) {
	resource, err := a.store.feedbackResourceLocked(ctx, seam.OpaqueID(task))
	if err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	if resource.Command != command {
		return seam.ReviewActionReceipt{}, errors.New("review: saved request-changes replay differs")
	}
	if resource.Delivery.WorkOriginID == "" {
		return seam.ReviewActionReceipt{}, errors.New("review: saved request-changes delivery is missing")
	}
	return seam.ReviewActionReceipt{TaskID: seam.OpaqueID(task), CommandID: command.CommandID, ProposalID: command.ProposalID, Action: command.Action, State: state, Feedback: &resource.Delivery}, nil
}

func (a *FeedbackAuthority) openProducerInTx(ctx context.Context, task seam.OpaqueID, identity seam.WorkProducerIdentity) (*conversation.WorkProducer, error) {
	validator := func(vctx context.Context, _ *ledger.WriteTx, got seam.WorkProducerIdentity, revision int64) error {
		if revision != 1 || got != identity {
			return errors.New("review: feedback producer identity changed")
		}
		resource, err := a.store.readFeedbackResource(vctx, task)
		if err != nil {
			return err
		}
		if resource.Producer != got || resource.Delivery.WorkOriginID != "" {
			return errors.New("review: feedback resource unavailable")
		}
		target, _, err := a.store.qualifyReviewOriginTx(vctx, nil, resource.Identity)
		if err != nil {
			return err
		}
		if target != resource.Target {
			return errors.New("review: feedback target is no longer accepted")
		}
		return nil
	}
	return a.conversations.NewWorkProducer(a.lifetime, identity, validator)
}

func (a *FeedbackAuthority) OpenProducer(ctx, lifetime context.Context, resourceID seam.OpaqueID) (*conversation.WorkProducer, seam.WorkProducerIdentity, error) {
	var zero seam.WorkProducerIdentity
	if a == nil || a.store == nil || a.store.book == nil || a.conversations == nil || lifetime == nil || lifetime.Err() != nil {
		return nil, zero, errors.New("review: feedback authority unavailable")
	}
	resource, err := a.store.readFeedbackResource(ctx, resourceID)
	if err != nil {
		return nil, zero, err
	}
	if resource.Delivery.WorkOriginID == "" {
		return nil, zero, errors.New("review: feedback delivery is not settled")
	}
	return a.producerForResource(lifetime, resource)
}

func (a *FeedbackAuthority) producerForResource(lifetime context.Context, resource FeedbackResource) (*conversation.WorkProducer, seam.WorkProducerIdentity, error) {
	if resource.RunReviewSet != nil {
		producer, err := a.runFeedbackProducer(lifetime, resource.Producer)
		return producer, resource.Producer, err
	}
	identity := resource.Producer
	resourceID := identity.ResourceID
	validator := func(vctx context.Context, _ *ledger.WriteTx, got seam.WorkProducerIdentity, revision int64) error {
		if revision != 1 || got != identity {
			return errors.New("review: feedback producer identity changed")
		}
		current, err := a.store.readFeedbackResource(vctx, resourceID)
		if err != nil {
			return err
		}
		if current.Producer != got || current.Delivery.WorkOriginID == "" {
			return errors.New("review: feedback resource unavailable")
		}
		target, _, err := a.store.qualifyReviewOriginTx(vctx, nil, current.Identity)
		if err != nil {
			return err
		}
		if target != current.Target {
			return errors.New("review: feedback target is no longer accepted")
		}
		return nil
	}
	producer, err := a.conversations.NewWorkProducer(lifetime, identity, validator)
	return producer, identity, err
}
