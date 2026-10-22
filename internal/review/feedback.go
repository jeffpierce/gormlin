package review

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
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
	if a == nil || a.store == nil || a.conversations == nil || a.lifetime == nil || a.lifetime.Err() != nil {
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
	// Read outside the writer: configuration refresh may call other consumers.
	// A failed refresh must not prevent replay of an already committed command.
	snapshot, configErr := a.readConfig(ctx)
	tx, err := a.store.ledger.BeginWrite(ctx)
	if err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	defer tx.Rollback()
	if err = a.store.endpoints.ValidateEndpointTx(ctx, tx, endpoint); err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	var savedDigest, taskID, state string
	err = tx.QueryRow(ctx, `SELECT request_digest,task_id,state FROM review_actions WHERE principal_id=? AND command_id=?`,
		string(endpoint.PrincipalID), string(command.CommandID)).Scan(&savedDigest, &taskID, &state)
	if err == nil {
		if savedDigest != requestDigest {
			return seam.ReviewActionReceipt{}, errors.New("review: changed same-command replay")
		}
		return replayFeedback(ctx, tx, taskID, command, state)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return seam.ReviewActionReceipt{}, err
	}
	if configErr != nil {
		return seam.ReviewActionReceipt{}, configErr
	}
	var originKind string
	if err = tx.QueryRow(ctx, `SELECT origin_kind FROM review_proposals WHERE proposal_id=? AND principal_id=?`, command.ProposalID, endpoint.PrincipalID).Scan(&originKind); err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	if originKind == "run_review_set" {
		return a.requestRunChangesTx(ctx, tx, endpoint, command, raw, requestDigest, snapshot.Revision)
	}

	var encoded, identityRaw, currentState, currentAttempt string
	var revision int64
	err = tx.QueryRow(ctx, `SELECT p.snapshot_json,p.identity_json,p.state,p.revision,COALESCE(t.current_attempt_id,'') FROM review_proposals p JOIN dag_tasks t ON t.task_id=p.task_id AND t.run_id=p.run_id WHERE p.proposal_id=? AND p.principal_id=?`,
		string(command.ProposalID), string(endpoint.PrincipalID)).Scan(&encoded, &identityRaw, &currentState, &revision, &currentAttempt)
	if err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	proposal, err := decodeProposal(encoded)
	if err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	var identity seam.DAGWorkerIdentity
	if err = json.Unmarshal([]byte(identityRaw), &identity); err != nil {
		return seam.ReviewActionReceipt{}, errors.New("review: retained proposing identity is invalid")
	}
	if revision != command.Revision || proposal.Snapshot.Digest != command.Digest || currentAttempt != string(proposal.AttemptID) ||
		currentState != "proposed" || identity.OperationID == "" || identity.ToolCallID == "" {
		return seam.ReviewActionReceipt{}, errors.New("review: request-changes target is stale or no longer proposed")
	}
	target, _, err := a.store.qualifyReviewOriginTx(ctx, tx, identity)
	if err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	if target.RunID != proposal.RunID || target.TaskID != proposal.TaskID || target.AttemptID != proposal.AttemptID || target.PrincipalID != endpoint.PrincipalID || target.Child.ConversationID == "" {
		return seam.ReviewActionReceipt{}, errors.New("review: proposing work no longer matches the retained proposal")
	}
	root, err := rootReviewIdentityTx(ctx, tx, identity)
	if err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	var acceptedRaw string
	if err = tx.QueryRow(ctx, `SELECT accepted_command_json FROM work_origins WHERE work_origin_id=?`, string(target.WorkOriginID)).Scan(&acceptedRaw); err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	var accepted struct {
		Binding    seam.WorkBindingIntent     `json:"binding"`
		RouteModel *seam.RouteModelCoordinate `json:"route_model"`
	}
	if json.Unmarshal([]byte(acceptedRaw), &accepted) != nil || (accepted.Binding.ModelBindingID == "") == (accepted.RouteModel == nil) {
		return seam.ReviewActionReceipt{}, errors.New("review: proposing model selection is unavailable")
	}
	current, err := a.conversations.ReadConversationCoordinateTx(ctx, tx, target.Child.ConversationID)
	if err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	if current.StandingAgentID != target.Child.StandingAgentID {
		return seam.ReviewActionReceipt{}, errors.New("review: proposing conversation identity changed")
	}

	task := seam.NewOpaqueID()
	producerIdentity := seam.WorkProducerIdentity{Kind: "review.feedback", ResourceID: task, PrincipalID: target.PrincipalID, StandingAgentID: target.Child.StandingAgentID, ConversationID: target.Child.ConversationID}
	resource := FeedbackResource{Command: command, Identity: identity, RootIdentity: root, Target: target, Binding: accepted.Binding, RouteModel: accepted.RouteModel, Producer: producerIdentity}
	encodedResource, err := json.Marshal(resource)
	if err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err = tx.Exec(ctx, `INSERT INTO review_actions(task_id,command_id,principal_id,proposal_id,request_digest,action,request_json,state,receipt_json,created_at,updated_at) VALUES(?,?,?,?,?,?,?,'queued',?,?,?)`, string(task), string(command.CommandID), string(endpoint.PrincipalID), string(command.ProposalID), requestDigest, command.Action, string(raw), string(encodedResource), now, now); err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	if _, err = tx.Exec(ctx, `UPDATE review_proposals SET state='changes_requested',revision=revision+1 WHERE proposal_id=? AND principal_id=? AND state='proposed' AND revision=?`, string(command.ProposalID), string(endpoint.PrincipalID), command.Revision); err != nil {
		return seam.ReviewActionReceipt{}, err
	}

	producer, err := a.openProducerInTx(ctx, task, producerIdentity)
	if err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	input := seam.WakeCreateCommand{CommandID: command.CommandID, ProducerRevision: 1, InboxOrigin: "operator", InboxSourceRef: "review feedback", ParentWorkOriginID: &target.WorkOriginID, Source: current, Destination: current, Binding: accepted.Binding, RouteModel: accepted.RouteModel, ExpectedConfigRevision: snapshot.Revision,
		Input: reviewFeedbackContent(command)}
	wake, err := a.conversations.AdmitInboxWakeTx(ctx, tx, producer, input)
	if err != nil {
		return seam.ReviewActionReceipt{}, fmt.Errorf("review: admit feedback wake: %w", err)
	}
	resource.Delivery = seam.ReviewFeedbackReceipt{WorkOriginID: wake.WorkOriginID, OperationID: wake.OperationID, ReceiptID: wake.ReceiptID, WakeSequence: wake.WakeSequence, ExecutionState: "queued"}
	encodedResource, err = json.Marshal(resource)
	if err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	if _, err = tx.Exec(ctx, `UPDATE review_actions SET receipt_json=?,updated_at=? WHERE task_id=? AND request_digest=?`, string(encodedResource), now, string(task), requestDigest); err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	if err = a.lifetime.Err(); err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	if err = tx.Commit(); err != nil {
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

func replayFeedback(ctx context.Context, tx *ledger.WriteTx, task string, command seam.ReviewCommand, state string) (seam.ReviewActionReceipt, error) {
	resource, err := readFeedbackResourceTx(ctx, tx, seam.OpaqueID(task))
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
	validator := func(vctx context.Context, vtx *ledger.WriteTx, got seam.WorkProducerIdentity, revision int64) error {
		if revision != 1 || got != identity {
			return errors.New("review: feedback producer identity changed")
		}
		resource, err := readFeedbackResourceTx(vctx, vtx, task)
		if err != nil {
			return err
		}
		if resource.Producer != got || resource.Delivery.WorkOriginID != "" {
			return errors.New("review: feedback resource unavailable")
		}
		target, _, err := a.store.qualifyReviewOriginTx(vctx, vtx, resource.Identity)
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
	if a == nil || a.store == nil || a.conversations == nil || lifetime == nil || lifetime.Err() != nil {
		return nil, zero, errors.New("review: feedback authority unavailable")
	}
	tx, err := a.store.ledger.BeginRead(ctx)
	if err != nil {
		return nil, zero, err
	}
	resource, err := readFeedbackResourceReadTx(ctx, tx, resourceID)
	tx.Close()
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
	validator := func(vctx context.Context, vtx *ledger.WriteTx, got seam.WorkProducerIdentity, revision int64) error {
		if revision != 1 || got != identity {
			return errors.New("review: feedback producer identity changed")
		}
		current, err := readFeedbackResourceTx(vctx, vtx, resourceID)
		if err != nil {
			return err
		}
		if current.Producer != got || current.Delivery.WorkOriginID == "" {
			return errors.New("review: feedback resource unavailable")
		}
		target, _, err := a.store.qualifyReviewOriginTx(vctx, vtx, current.Identity)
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
