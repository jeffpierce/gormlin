package library

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type AnswerForwardLink struct {
	PrincipalID, SourceConversationID, SourceOperationID, SourceMessageID string
	PayloadDigest, AnswerID                                               string
	Destination                                                           seam.ConversationCoordinate
	StandingRouteID                                                       seam.OpaqueID
	StandingRouteRevision                                                 int64
	AdmittedOperationID                                                   seam.OpaqueID
	AdmittedAt                                                            time.Time
}

type answerForwardReader interface {
	QueryRow(context.Context, string, ...any) *sql.Row
}

func LoadAnswerForwardByAnswerTx(ctx context.Context, q answerForwardReader, principal, answerID string) (*AnswerForwardLink, error) {
	if principal == "" || answerID == "" {
		return nil, fmt.Errorf("browser answer forward: principal and answer are required")
	}
	return loadAnswerForward(ctx, q, `WHERE principal_id=? AND answer_id=?`, principal, answerID)
}

func LoadAnswerForwardBySourceTx(ctx context.Context, q answerForwardReader, principal, conversation, operation string) (*AnswerForwardLink, error) {
	if principal == "" || conversation == "" || operation == "" {
		return nil, fmt.Errorf("browser answer forward: source identity is required")
	}
	return loadAnswerForward(ctx, q, `WHERE principal_id=? AND source_conversation_id=? AND source_operation_id=?`, principal, conversation, operation)
}

func loadAnswerForward(ctx context.Context, q answerForwardReader, where string, args ...any) (*AnswerForwardLink, error) {
	var link AnswerForwardLink
	var destinationAgent, admittedAt string
	err := q.QueryRow(ctx, `SELECT principal_id,source_conversation_id,source_operation_id,source_message_id,payload_digest,answer_id,
		destination_conversation_id,destination_standing_agent_id,destination_head_id,destination_generation,standing_route_id,standing_route_revision,
		admitted_operation_id,admitted_at FROM browser_library_answer_forwards `+where, args...).Scan(
		&link.PrincipalID, &link.SourceConversationID, &link.SourceOperationID, &link.SourceMessageID, &link.PayloadDigest, &link.AnswerID,
		&link.Destination.ConversationID, &destinationAgent, &link.Destination.HeadID, &link.Destination.Generation, &link.StandingRouteID,
		&link.StandingRouteRevision, &link.AdmittedOperationID, &admittedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	link.Destination.StandingAgentID = seam.OpaqueID(destinationAgent)
	link.AdmittedAt, err = time.Parse(time.RFC3339Nano, admittedAt)
	if err != nil {
		return nil, fmt.Errorf("browser answer forward: admitted_at: %w", err)
	}
	return &link, nil
}

// InsertAnswerForwardTx must run in the same write transaction as dispatch
// admission. A uniqueness error is intentionally surfaced to reject a second
// send of the same retained answer.
func InsertAnswerForwardTx(ctx context.Context, tx *ledger.WriteTx, link AnswerForwardLink) error {
	if tx == nil || link.PrincipalID == "" || link.SourceConversationID == "" || link.SourceOperationID == "" ||
		link.SourceMessageID == "" || link.PayloadDigest == "" || link.AnswerID == "" || link.Destination.ConversationID == "" ||
		link.Destination.StandingAgentID == "" || link.Destination.HeadID == "" || link.StandingRouteID == "" ||
		link.StandingRouteRevision <= 0 || link.AdmittedOperationID == "" || link.AdmittedAt.IsZero() {
		return fmt.Errorf("browser answer forward: invalid link")
	}
	_, err := tx.Exec(ctx, `INSERT INTO browser_library_answer_forwards(
		principal_id,source_conversation_id,source_operation_id,source_message_id,payload_digest,answer_id,
		destination_conversation_id,destination_standing_agent_id,destination_head_id,destination_generation,
		standing_route_id,standing_route_revision,admitted_operation_id,admitted_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, link.PrincipalID, link.SourceConversationID, link.SourceOperationID, link.SourceMessageID,
		link.PayloadDigest, link.AnswerID, link.Destination.ConversationID, link.Destination.StandingAgentID, link.Destination.HeadID,
		link.Destination.Generation, link.StandingRouteID, link.StandingRouteRevision, link.AdmittedOperationID, link.AdmittedAt.UTC().Format(time.RFC3339Nano))
	return err
}
