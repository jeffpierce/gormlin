package conversation

import (
	"context"
	"database/sql"
	"errors"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func validateProducerParent(ctx context.Context, tx *ledger.WriteTx, identity seam.WorkProducerIdentity, cmd seam.ChildCreateCommand) error {
	var principal seam.OpaqueID
	if err := tx.QueryRow(ctx, `SELECT principal_id FROM conversation_principals WHERE singleton=1`).Scan(&principal); errors.Is(err, sql.ErrNoRows) {
		return producerUnavailable("principal_missing")
	} else if err != nil {
		return err
	} else if principal != identity.PrincipalID {
		return producerUnavailable("principal_mismatch")
	}
	current, err := coordinateTx(ctx, tx, identity.ConversationID)
	if err != nil {
		return err
	}
	if identity.StandingAgentID != current.StandingAgentID || cmd.Source != current || cmd.Destination != current || cmd.Source != cmd.Destination {
		return generationStale("parent_coordinate_stale")
	}
	return nil
}

func validateStandingAgent(ctx context.Context, tx *ledger.WriteTx, id seam.OpaqueID) error {
	var count int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM standing_agents WHERE standing_agent_id=?`, string(id)).Scan(&count); err != nil {
		return err
	}
	if count != 1 {
		return conversationMissing("standing_agent_missing")
	}
	return nil
}

func validateParentOrigin(ctx context.Context, tx *ledger.WriteTx, id *seam.OpaqueID, parent seam.ConversationCoordinate) error {
	if id == nil {
		return nil
	}
	var destination, destinationAgent string
	var child, childAgent sql.NullString
	err := tx.QueryRow(ctx, `SELECT destination_conversation_id,destination_standing_agent_id,
		child_conversation_id,child_standing_agent_id FROM work_origins WHERE work_origin_id=?`, string(*id)).Scan(
		&destination, &destinationAgent, &child, &childAgent)
	if errors.Is(err, sql.ErrNoRows) {
		return conversationMissing("parent_work_origin_missing")
	}
	if err != nil {
		return err
	}
	if (destination == string(parent.ConversationID) && destinationAgent == string(parent.StandingAgentID)) ||
		(child.Valid && child.String == string(parent.ConversationID) && childAgent.Valid && childAgent.String == string(parent.StandingAgentID)) {
		return nil
	}
	return conversationMissing("parent_work_origin_scope")
}

func parentRootTx(ctx context.Context, tx *ledger.WriteTx, id seam.OpaqueID) (seam.OpaqueID, error) {
	var root seam.OpaqueID
	err := tx.QueryRow(ctx, `SELECT root_conversation_id FROM conversation_metadata WHERE conversation_id=?`, string(id)).Scan(&root)
	if errors.Is(err, sql.ErrNoRows) {
		return "", conversationMissing("parent_metadata_missing")
	}
	return root, err
}

func insertWorkOrigin(ctx context.Context, tx *ledger.WriteTx, key string, identity seam.WorkProducerIdentity, cmd seam.ChildCreateCommand, acceptedJSON []byte, digest string, resultJSON []byte, result seam.ChildAdmission) error {
	_, err := tx.Exec(ctx, `INSERT INTO work_origins(
		work_origin_id,producer_key,producer_kind,resource_id,principal_id,standing_agent_id,producer_conversation_id,
		command_id,producer_revision,parent_work_origin_id,source_conversation_id,source_standing_agent_id,source_head_id,source_generation,
		destination_conversation_id,destination_standing_agent_id,destination_head_id,destination_generation,
		child_conversation_id,child_standing_agent_id,child_head_id,child_generation,root_conversation_id,config_revision,
		request_digest,accepted_command_json,result_json,operation_id,trace_id,receipt_id,created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		string(result.WorkOriginID), key, identity.Kind, string(identity.ResourceID), string(identity.PrincipalID), string(identity.StandingAgentID), string(identity.ConversationID),
		string(cmd.CommandID), cmd.ProducerRevision, nullableOpaque(cmd.ParentWorkOriginID), string(cmd.Source.ConversationID), string(cmd.Source.StandingAgentID), string(cmd.Source.HeadID), cmd.Source.Generation,
		string(cmd.Destination.ConversationID), string(cmd.Destination.StandingAgentID), string(cmd.Destination.HeadID), cmd.Destination.Generation,
		string(result.Child.ConversationID), string(result.Child.StandingAgentID), string(result.Child.HeadID), result.Child.Generation, string(result.RootConversationID), cmd.ExpectedConfigRevision,
		digest, string(acceptedJSON), string(resultJSON), string(result.OperationID), string(result.TraceID), string(result.ReceiptID), result.CreatedAt.UTC().Format("2006-01-02T15:04:05.999999999Z07:00"))
	return err
}

func nullableOpaque(id *seam.OpaqueID) any {
	if id == nil {
		return nil
	}
	return string(*id)
}

func admissionProtocol(reason, message string) error {
	return seam.TypedError{Code: seam.CodeProtocolUnqualified, Phase: seam.PhaseValidation,
		Retryability: seam.RetryNever, Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone,
		Presentation: seam.PresentationUserAction, Message: message,
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/conversation", Type: reason}}
}

func admissionConflict(reason, message string) error {
	return seam.TypedError{Code: seam.CodeConversationActionConflict, Phase: seam.PhaseValidation,
		Retryability: seam.RetryNever, Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone,
		Presentation: seam.PresentationUserAction, Message: message,
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/conversation", Type: reason}}
}

func generationStale(reason string) error {
	return seam.TypedError{Code: seam.CodeGenerationStale, Phase: seam.PhaseValidation,
		Retryability: seam.RetryReconcileFirst, Fallback: seam.FallbackNever, Resumption: seam.ResumptionReconcileBeforeRetry,
		Presentation: seam.PresentationUserAction, Message: "The parent conversation coordinate is stale.",
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/conversation", Type: reason}}
}

func conversationMissing(reason string) error {
	return seam.TypedError{Code: seam.CodeConversationMissing, Phase: seam.PhaseValidation,
		Retryability: seam.RetryNever, Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone,
		Presentation: seam.PresentationUserAction, Message: "The requested conversation identity is unavailable.",
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/conversation", Type: reason}}
}

func configAdmissionError(reason, message string) error {
	return seam.TypedError{Code: seam.CodeConfigInvalid, Phase: seam.PhaseValidation,
		Retryability: seam.RetryNever, Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone,
		Presentation: seam.PresentationUserAction, Message: message,
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/conversation", Type: reason}}
}

func attachmentRefusal(reason string) error {
	return seam.TypedError{Code: seam.CodeAttachmentStale, Phase: seam.PhaseValidation,
		Retryability: seam.RetryReconcileFirst, Fallback: seam.FallbackNever, Resumption: seam.ResumptionReconcileBeforeRetry,
		Presentation: seam.PresentationUserAction, Message: "The exact invoking attachment is unavailable.",
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/conversation", Type: reason}}
}

func admissionErrorCode(err error) seam.Code {
	var typed seam.TypedError
	if errors.As(err, &typed) {
		return typed.Code
	}
	return seam.CodeRouteUnavailable
}

func admissionErrorCause(err error) string {
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.UnderlyingCause.Type != "" {
		return typed.UnderlyingCause.Type
	}
	return "storage_error"
}

func safeLogID(id seam.OpaqueID) string {
	if len(id) > 512 {
		return ""
	}
	return string(id)
}

// Child ownership belongs to its durable conversation, including later inbox
// operations. It does not disappear when a follow-up has no Work invocation.
func childConversationTx(ctx context.Context, q catalogReader, conversation, principal seam.OpaqueID) (bool, error) {
	var child bool
	err := q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM work_origins WHERE origin_kind='child' AND child_conversation_id=? AND principal_id=?)`, conversation, principal).Scan(&child)
	return child, err
}
