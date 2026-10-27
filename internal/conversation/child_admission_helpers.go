package conversation

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func validateProducerParent(ctx context.Context, identity seam.WorkProducerIdentity, cmd seam.ChildCreateCommand) error {
	principal, err := joinCurrentPrincipal(ctx)
	if err != nil {
		return err
	}
	if principal == "" {
		return producerUnavailable("principal_missing")
	} else if principal != identity.PrincipalID {
		return producerUnavailable("principal_mismatch")
	}
	current, err := coordinateTx(ctx, nil, identity.ConversationID)
	if err != nil {
		return err
	}
	if identity.StandingAgentID != current.StandingAgentID || cmd.Source != current || cmd.Destination != current || cmd.Source != cmd.Destination {
		return generationStale("parent_coordinate_stale")
	}
	return nil
}

func validateStandingAgent(ctx context.Context, id seam.OpaqueID) error {
	if err := joinStandingAgentExists(ctx, id); err != nil {
		return err
	}
	return nil
}

// validateParentOrigin accepts a parent work origin that is a child admitted
// to, or running in, the parent conversation.
func validateParentOrigin(_ context.Context, _ *ledger.WriteTx, id *seam.OpaqueID, parent seam.ConversationCoordinate) error {
	if id == nil {
		return nil
	}
	for _, rec := range allLoadedChildOrigins() {
		adm := rec.Admission
		if adm.WorkOriginID != *id {
			continue
		}
		if (adm.Destination.ConversationID == parent.ConversationID && adm.Destination.StandingAgentID == parent.StandingAgentID) ||
			(adm.Child.ConversationID == parent.ConversationID && adm.Child.StandingAgentID == parent.StandingAgentID) {
			return nil
		}
		return conversationMissing("parent_work_origin_scope")
	}
	return conversationMissing("parent_work_origin_missing")
}

func parentRootTx(ctx context.Context, _ *ledger.WriteTx, id seam.OpaqueID) (seam.OpaqueID, error) {
	return joinConversationRoot(ctx, id)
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

// Child ownership belongs to its conversation, including later inbox
// operations. It does not disappear when a follow-up has no Work invocation.
func childConversationTx(_ context.Context, _ catalogReader, conversation, principal seam.OpaqueID) (bool, error) {
	for _, rec := range allLoadedChildOrigins() {
		if rec.Admission.Child.ConversationID == conversation && rec.Admission.Producer.PrincipalID == principal {
			return true, nil
		}
	}
	return false, nil
}
