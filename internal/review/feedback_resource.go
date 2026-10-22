package review

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type feedbackQuery interface {
	QueryRow(context.Context, string, ...any) *sql.Row
}

func readFeedbackResourceTx(ctx context.Context, tx *ledger.WriteTx, resourceID seam.OpaqueID) (FeedbackResource, error) {
	return readFeedbackResource(ctx, tx, resourceID)
}
func readFeedbackResourceReadTx(ctx context.Context, tx *ledger.ReadTx, resourceID seam.OpaqueID) (FeedbackResource, error) {
	return readFeedbackResource(ctx, tx, resourceID)
}

func readFeedbackResource(ctx context.Context, q feedbackQuery, resourceID seam.OpaqueID) (FeedbackResource, error) {
	var out FeedbackResource
	var action, task, proposalID, principal, savedDigest, requestRaw, resourceRaw, state, proposalState, commandID string
	var proposalRevision int64
	var proposalSnapshot, proposalIdentity string
	var runID, taskID, attemptID, operationID, toolCallID string
	err := q.QueryRow(ctx, `SELECT a.action,a.task_id,a.proposal_id,a.principal_id,a.request_digest,a.request_json,a.receipt_json,a.state,
   p.revision,p.snapshot_json,p.identity_json,p.run_id,COALESCE(p.task_id,''),COALESCE(p.attempt_id,''),COALESCE(p.operation_id,''),COALESCE(p.tool_call_id,''),p.state,a.command_id
   FROM review_actions a JOIN review_proposals p ON p.proposal_id=a.proposal_id WHERE a.task_id=?`, string(resourceID)).
		Scan(&action, &task, &proposalID, &principal, &savedDigest, &requestRaw, &resourceRaw, &state, &proposalRevision, &proposalSnapshot, &proposalIdentity, &runID, &taskID, &attemptID, &operationID, &toolCallID, &proposalState, &commandID)
	if err != nil {
		return out, err
	}
	if action != "request_changes" || task != string(resourceID) || resourceRaw == "" || len(resourceRaw) > 16<<20 {
		return out, errors.New("review: feedback resource action is invalid")
	}
	var command seam.ReviewCommand
	if json.Unmarshal([]byte(requestRaw), &command) != nil || digest([]byte(requestRaw)) != savedDigest ||
		command.Action != action || command.ProposalID != seam.OpaqueID(proposalID) || command.CommandID == "" || command.CommandID != seam.OpaqueID(commandID) || command.Feedback == "" {
		return out, errors.New("review: feedback command receipt is invalid")
	}
	if json.Unmarshal([]byte(resourceRaw), &out) != nil {
		return out, errors.New("review: feedback resource receipt is invalid")
	}
	if out.RunReviewSet != nil {
		return readRunFeedbackResource(ctx, q, resourceID, out, command, seam.OpaqueID(principal), seam.OpaqueID(runID), proposalSnapshot, proposalState, proposalRevision, state)
	}
	if json.Unmarshal([]byte(resourceRaw), &out) != nil || out.Command != command || out.Producer.ResourceID != resourceID ||
		out.Producer.Kind != "review.feedback" || out.Producer.PrincipalID != seam.OpaqueID(principal) || out.Identity.OperationID == "" ||
		out.Identity.ToolCallID == "" || out.Target.RunID == "" || out.Target.TaskID == "" || out.Target.AttemptID == "" ||
		out.Target.Child.ConversationID == "" || out.Target.Child.StandingAgentID == "" || out.RootIdentity.Origin.Kind != "work" ||
		out.RootIdentity.Origin.Work == nil || out.RootIdentity.Origin.Work.Producer.Kind != "dag.run" {
		return FeedbackResource{}, errors.New("review: feedback resource receipt is invalid")
	}
	var savedIdentity seam.DAGWorkerIdentity
	if json.Unmarshal([]byte(proposalIdentity), &savedIdentity) != nil || !reflect.DeepEqual(savedIdentity, out.Identity) ||
		out.Target.RunID != seam.OpaqueID(runID) || out.Target.TaskID != seam.OpaqueID(taskID) ||
		out.Target.AttemptID != seam.OpaqueID(attemptID) || out.Target.PrincipalID != out.Producer.PrincipalID ||
		out.Target.Child.ConversationID != out.Producer.ConversationID || out.Target.Child.StandingAgentID != out.Producer.StandingAgentID ||
		out.Target.WorkOriginID == "" || out.Target.OperationID != seam.OpaqueID(operationID) ||
		out.Command.Digest == "" || ((out.Binding.ModelBindingID == "") != (out.RouteModel != nil)) {
		return FeedbackResource{}, errors.New("review: feedback resource target is invalid")
	}
	var proposal struct {
		Snapshot struct {
			Digest string `json:"digest"`
		} `json:"snapshot"`
	}
	if json.Unmarshal([]byte(proposalSnapshot), &proposal) != nil || proposal.Snapshot.Digest != out.Command.Digest ||
		out.Identity.OperationID != seam.OpaqueID(operationID) || out.Identity.ToolCallID != toolCallID {
		return FeedbackResource{}, errors.New("review: feedback source proposal is inconsistent")
	}
	settled := out.Delivery != (seam.ReviewFeedbackReceipt{})
	if state != "queued" || !((proposalState == "proposed" && proposalRevision == command.Revision && !settled) ||
		(proposalState == "changes_requested" && proposalRevision == command.Revision+1)) {
		return FeedbackResource{}, errors.New("review: feedback resource is not queued for this proposal revision")
	}
	if settled && (out.Delivery.WorkOriginID == "" || out.Delivery.OperationID == "" || out.Delivery.ReceiptID == "" ||
		out.Delivery.WakeSequence < 1 || out.Delivery.ExecutionState != "queued" || out.Delivery.ProviderOperationID != "") {
		return FeedbackResource{}, errors.New("review: feedback delivery receipt is incomplete")
	}
	var acceptedRaw string
	if err := q.QueryRow(ctx, `SELECT accepted_command_json FROM work_origins WHERE work_origin_id=?`, string(out.Target.WorkOriginID)).Scan(&acceptedRaw); err != nil {
		return FeedbackResource{}, err
	}
	var accepted struct {
		Binding    seam.WorkBindingIntent     `json:"binding"`
		RouteModel *seam.RouteModelCoordinate `json:"route_model"`
	}
	if json.Unmarshal([]byte(acceptedRaw), &accepted) != nil || accepted.Binding != out.Binding || !reflect.DeepEqual(accepted.RouteModel, out.RouteModel) {
		return FeedbackResource{}, errors.New("review: feedback model selection differs from its proposing work")
	}
	return out, nil
}
