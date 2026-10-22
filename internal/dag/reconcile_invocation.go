package dag

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func readDAGInvocationTx(ctx context.Context, store *conversation.Store, q conversation.StoreBoundWorkInvocationReader, origin seam.OpaqueID, operation seam.OpaqueID) (conversation.QualifiedWorkInvocation, bool, error) {
	var identity seam.WorkProducerIdentity
	if err := q.QueryRow(ctx, `SELECT producer_kind,resource_id,principal_id,standing_agent_id,producer_conversation_id
	 FROM work_origins WHERE work_origin_id=?`, origin).Scan(&identity.Kind, &identity.ResourceID, &identity.PrincipalID, &identity.StandingAgentID, &identity.ConversationID); err != nil {
		return conversation.QualifiedWorkInvocation{}, false, err
	}
	if identity.Kind != producerKind {
		return conversation.QualifiedWorkInvocation{}, false, invalid("invocation_producer", "The work origin is not a Jobs producer.")
	}
	var out conversation.QualifiedWorkInvocation
	var err error
	if operation == "" {
		out, err = store.ReadLatestQualifiedWorkInvocationTx(ctx, q, identity, origin)
	} else {
		out, err = store.ReadQualifiedWorkInvocationTx(ctx, q, identity, origin, operation)
	}
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.UnderlyingCause.Type == "work_invocation_missing" {
		return conversation.QualifiedWorkInvocation{}, false, nil
	}
	return out, err == nil, err
}
