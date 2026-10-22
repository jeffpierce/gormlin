package conversation

import (
	"context"
	"database/sql"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func registeredWorkInvocationTx(ctx context.Context, q catalogReader, operation seam.OpaqueID) (bool, error) {
	var registered int
	err := q.QueryRow(ctx, `SELECT EXISTS(
		SELECT 1 FROM work_invocations WHERE operation_id=?
		UNION ALL SELECT 1 FROM work_continuation_invocations WHERE operation_id=?)`,
		string(operation), string(operation)).Scan(&registered)
	return registered != 0, err
}

// qualifyConversationResultAnchorTx accepts only an invocation in this exact
// origin whose accepted execution target is the supplemental result's
// conversation. The shared reader qualifies that invocation's full committed
// rollover chain and retained accepted head before local ordering is checked.
func qualifyConversationResultAnchorTx(ctx context.Context, q catalogQueryReader, producer seam.WorkProducerIdentity, origin seam.OpaqueID, later seam.Accepted, fileStores ...*TranscriptFiles) error {
	var operation seam.OpaqueID
	err := q.QueryRow(ctx, `SELECT i.operation_id FROM (
		SELECT operation_id,1 sequence FROM work_invocations WHERE work_origin_id=?
		UNION ALL SELECT operation_id,sequence FROM work_continuation_invocations WHERE work_origin_id=?
	) i JOIN dispatch_intents d ON d.operation_id=i.operation_id
	JOIN conversation_frames first ON first.operation_id=i.operation_id AND first.conversation_id=d.conversation_id
		AND first.event_key='accepted' AND first.schema_version=?
	JOIN conversation_frames later_frame ON later_frame.operation_id=? AND later_frame.conversation_id=d.conversation_id
		AND later_frame.event_key='accepted' AND later_frame.schema_version=?
	WHERE d.conversation_id=? AND first.conversation_sequence<later_frame.conversation_sequence
	ORDER BY first.conversation_sequence DESC LIMIT 1`,
		string(origin), string(origin), seam.SchemaAccepted, string(later.OperationID), seam.SchemaAccepted,
		string(later.ConversationID)).Scan(&operation)
	if errors.Is(err, sql.ErrNoRows) {
		return admissionProtocol("child_conversation_anchor", "The supplemental result is outside this child work origin's accepted execution conversations.")
	}
	if err != nil {
		return err
	}
	anchor, err := ReadQualifiedWorkInvocationTx(ctx, q, producer, origin, operation, fileStores...)
	if err != nil {
		return err
	}
	accepted := anchor.Invocation.Accepted
	if accepted.ConversationID != later.ConversationID || accepted.StandingAgentID != later.StandingAgentID ||
		later.ExpectedConversationGeneration < accepted.ExpectedConversationGeneration {
		return admissionProtocol("child_conversation_anchor", "The supplemental result does not follow its qualified accepted execution target.")
	}
	var anchorSequence, laterSequence int64
	err = q.QueryRow(ctx, `SELECT first.conversation_sequence,later.conversation_sequence FROM conversation_frames first
		JOIN conversation_frames later ON later.conversation_id=first.conversation_id
		WHERE first.operation_id=? AND first.event_key='accepted' AND first.schema_version=?
		AND later.operation_id=? AND later.event_key='accepted' AND later.schema_version=?`,
		string(accepted.OperationID), seam.SchemaAccepted, string(later.OperationID), seam.SchemaAccepted).
		Scan(&anchorSequence, &laterSequence)
	if err != nil {
		return err
	}
	if laterSequence <= anchorSequence {
		return admissionProtocol("child_conversation_order", "The supplemental result does not follow its accepted work invocation.")
	}
	return nil
}
