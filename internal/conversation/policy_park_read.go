package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	policyParkDefaultPageSize = 50
	policyParkMaxPageSize     = 100
)

func (s *Store) ReadPolicyParks(ctx context.Context, query seam.PolicyParkQuery) (seam.PolicyParkPage, error) {
	out := seam.PolicyParkPage{Items: make([]seam.PolicyParkView, 0)}
	if s == nil || s.ledger == nil || query.PrincipalID == "" {
		return out, journalError(seam.CodeProtocolUnqualified, "park_query_identity", "A conversation principal is required.")
	}
	limit := query.Limit
	if limit == 0 {
		limit = policyParkDefaultPageSize
	}
	if limit < 1 || limit > policyParkMaxPageSize {
		return out, journalError(seam.CodeProtocolUnqualified, "park_query_limit", "The policy park page size is outside its supported range.")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Close()
	var catalogPrincipal string
	if err := tx.QueryRow(ctx, `SELECT principal_id FROM conversation_principals WHERE singleton=1`).Scan(&catalogPrincipal); err != nil {
		return out, err
	}
	if catalogPrincipal != string(query.PrincipalID) {
		return out, catalogError(seam.CodeAttachmentStale, "park_query_principal_mismatch", "The policy park principal no longer matches this conversation catalog.")
	}
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM conversation_policy_parks
		WHERE principal_id=? AND (?='' OR operation_id=?) AND state IN `+activePolicyParkStatesSQL,
		catalogPrincipal, string(query.OperationID), string(query.OperationID)).Scan(&out.Total); err != nil {
		return out, err
	}
	rows, err := tx.Query(ctx, `SELECT p.park_id,p.principal_id,p.conversation_id,p.operation_id,p.attempt_id,p.state,p.reason,p.revision,
		json_extract(p.checkpoint_json,'$.schema_version'),json_extract(p.checkpoint_json,'$.operation_id'),
		json_extract(p.checkpoint_json,'$.pending_attempt_id'),json_extract(p.checkpoint_json,'$.phase'),
		json_type(p.checkpoint_json,'$.working_revision'),json_extract(p.checkpoint_json,'$.working_revision')>=0,
		json_type(p.checkpoint_json,'$.state'),json_extract(p.checkpoint_json,'$.boundary_digest'),p.owner_json,p.created_at,p.updated_at,u.projection_json
		FROM conversation_policy_parks p JOIN usage_attempts u ON u.attempt_id=p.attempt_id
		WHERE p.principal_id=? AND (?='' OR p.operation_id=?) AND p.park_id>?
		AND p.state IN `+activePolicyParkStatesSQL+` ORDER BY p.park_id LIMIT ?`,
		catalogPrincipal, string(query.OperationID), string(query.OperationID), string(query.After), limit+1)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var row policyParkReadRow
		if err := rows.Scan(&row.ParkID, &row.PrincipalID, &row.ConversationID, &row.OperationID, &row.AttemptID,
			&row.State, &row.Reason, &row.Revision, &row.CheckpointSchema, &row.CheckpointOperation, &row.CheckpointAttempt,
			&row.CheckpointPhase, &row.CheckpointRevisionType, &row.CheckpointRevisionNonnegative, &row.CheckpointStateType,
			&row.CheckpointBoundaryDigest,
			&row.OwnerJSON, &row.CreatedAt, &row.UpdatedAt, &row.UsageJSON); err != nil {
			return seam.PolicyParkPage{Items: []seam.PolicyParkView{}}, err
		}
		if len(out.Items) == limit {
			out.HasMore = true
			break
		}
		item, err := readPolicyParkItem(ctx, tx, row, query.PrincipalID)
		if err != nil {
			return seam.PolicyParkPage{Items: []seam.PolicyParkView{}}, err
		}
		out.Items = append(out.Items, item)
	}
	if err := rows.Err(); err != nil {
		return seam.PolicyParkPage{Items: []seam.PolicyParkView{}}, err
	}
	return out, nil
}

type policyParkReadRow struct {
	ParkID, PrincipalID, ConversationID, OperationID, AttemptID  string
	State, Reason, OwnerJSON                                     string
	CheckpointSchema, CheckpointOperation, CheckpointAttempt     sql.NullString
	CheckpointPhase, CheckpointRevisionType, CheckpointStateType sql.NullString
	CheckpointBoundaryDigest                                     sql.NullString
	CheckpointRevisionNonnegative                                sql.NullInt64
	Revision                                                     int64
	CreatedAt, UpdatedAt, UsageJSON                              string
}

func readPolicyParkItem(ctx context.Context, tx *ledger.ReadTx, row policyParkReadRow, principal seam.OpaqueID) (seam.PolicyParkView, error) {
	var out seam.PolicyParkView
	if row.PrincipalID != string(principal) || row.ParkID == "" || row.ParkID != row.AttemptID || row.OperationID == "" ||
		row.ConversationID == "" || row.Revision < 1 ||
		len(row.OwnerJSON) == 0 || len(row.OwnerJSON) > maxJournalPayload || len(row.UsageJSON) == 0 || len(row.UsageJSON) > maxJournalPayload {
		return out, policyParkMalformed("park_row_identity_invalid", nil)
	}
	if !policyParkIsActive(row.State) {
		return out, policyParkMalformed("park_row_state_invalid", nil)
	}
	if !validPolicyParkCheckpointHeader(row) {
		return out, policyParkMalformed("park_checkpoint_invalid", nil)
	}
	var usage seam.UsageAttemptView
	if err := json.Unmarshal([]byte(row.UsageJSON), &usage); err != nil {
		return out, policyParkMalformed("usage_projection_invalid", err)
	}
	if err := qualifyPolicyParkBoundary(usage, seam.OpaqueID(row.AttemptID)); err != nil ||
		usage.Attribution.OperationID != seam.OpaqueID(row.OperationID) || usage.Attribution.ConversationID != seam.OpaqueID(row.ConversationID) ||
		usage.Reason != row.Reason {
		return out, policyParkMalformed("park_usage_source_mismatch", err)
	}
	if err := qualifyRetainedRequestDecision(ctx, tx, usage); err != nil {
		return out, err
	}
	dispatch, err := qualifyPolicyParkDispatch(ctx, tx, usage, principal, nil)
	if err != nil {
		return out, err
	}
	var owner policyParkOwner
	if json.Unmarshal([]byte(row.OwnerJSON), &owner) != nil || !sameJSON(dispatch.Owner, owner) {
		return out, policyParkMalformed("park_owner_source_mismatch", nil)
	}
	createdAt, err := time.Parse(time.RFC3339Nano, row.CreatedAt)
	if err != nil {
		return out, policyParkMalformed("park_created_at_invalid", err)
	}
	updatedAt, err := time.Parse(time.RFC3339Nano, row.UpdatedAt)
	if err != nil {
		return out, policyParkMalformed("park_updated_at_invalid", err)
	}
	out = seam.PolicyParkView{ParkID: seam.OpaqueID(row.ParkID), PrincipalID: principal,
		ConversationID: seam.OpaqueID(row.ConversationID), OperationID: seam.OpaqueID(row.OperationID), AttemptID: seam.OpaqueID(row.AttemptID),
		StandingAgentID: usage.Attribution.StandingAgentID,
		State:           row.State, Reason: row.Reason, Revision: uint64(row.Revision), CreatedAt: createdAt.UTC(), UpdatedAt: updatedAt.UTC(),
		RequestPolicy: usage.PolicyDecision, TimePolicy: usage.TimePolicyDecision}
	out.MoneyPolicy = usage.MoneyPolicyDecision
	return out, nil
}

func validPolicyParkCheckpointHeader(row policyParkReadRow) bool {
	return row.CheckpointSchema.Valid && row.CheckpointSchema.String == seam.PolicyParkCheckpointSchema &&
		row.CheckpointOperation.Valid && row.CheckpointOperation.String == row.OperationID &&
		row.CheckpointAttempt.Valid && row.CheckpointAttempt.String == row.AttemptID &&
		row.CheckpointPhase.Valid && (row.CheckpointPhase.String == "dispatch" || row.CheckpointPhase.String == "context_compaction") &&
		row.CheckpointRevisionType.Valid && row.CheckpointRevisionType.String == "integer" &&
		row.CheckpointRevisionNonnegative.Valid && row.CheckpointRevisionNonnegative.Int64 == 1 &&
		row.CheckpointStateType.Valid && row.CheckpointStateType.String == "object" &&
		row.CheckpointBoundaryDigest.Valid && validPolicyBoundaryDigest(row.CheckpointBoundaryDigest.String)
}

var _ seam.PolicyParkReader = (*Store)(nil)
