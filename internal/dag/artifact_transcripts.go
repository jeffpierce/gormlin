package dag

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type transcriptQuery interface {
	conversation.StoreBoundWorkInvocationReader
	Query(context.Context, string, ...any) (*sql.Rows, error)
}

// ResolveRunTranscriptTargets discovers only the run parent and accepted
// invocations on each exact admitted Jobs attempt. Each continuation is read
// through conversation's complete qualified-chain authority.
func (s *Store) ResolveRunTranscriptTargets(ctx context.Context, run seam.OpaqueID) ([]seam.RunTranscriptTarget, error) {
	if s == nil || s.ledger == nil || run == "" {
		return nil, invalid("artifact_transcript_run", "A retained Jobs run is required.")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Close()
	return s.resolveRunTranscriptTargetsTx(ctx, tx, run)
}

func (s *Store) resolveRunTranscriptTargetsTx(ctx context.Context, q transcriptQuery, run seam.OpaqueID) ([]seam.RunTranscriptTarget, error) {
	var principal, parent, standing, head string
	var generation int
	if err := q.QueryRow(ctx, `SELECT principal_id,parent_conversation_id,parent_standing_agent_id,parent_head_id,parent_generation FROM dag_runs WHERE run_id=?`, string(run)).Scan(&principal, &parent, &standing, &head, &generation); err != nil {
		return nil, err
	}
	parentCoordinate := seam.ConversationCoordinate{ConversationID: seam.OpaqueID(parent), StandingAgentID: seam.OpaqueID(standing), HeadID: seam.OpaqueID(head), Generation: generation}
	out := []seam.RunTranscriptTarget{}
	if read, ok := q.(*ledger.ReadTx); ok {
		lineage, lineageErr := s.conversations.ReadInboxLineageReadTx(ctx, read, parentCoordinate)
		if lineageErr != nil {
			return nil, lineageErr
		}
		for _, coordinate := range lineage {
			out = append(out, seam.RunTranscriptTarget{RunID: run, ConversationID: coordinate.ConversationID, StandingAgentID: coordinate.StandingAgentID, HeadID: coordinate.HeadID, Generation: coordinate.Generation})
		}
	} else {
		out = append(out, seam.RunTranscriptTarget{RunID: run, ConversationID: parentCoordinate.ConversationID, StandingAgentID: parentCoordinate.StandingAgentID, HeadID: parentCoordinate.HeadID, Generation: parentCoordinate.Generation})
	}
	rows, err := q.Query(ctx, `SELECT t.task_id,a.attempt_id,a.work_origin_id,a.child_receipt_id,a.child_json FROM dag_tasks t JOIN dag_attempts a ON a.task_id=t.task_id WHERE t.run_id=? AND a.work_origin_id IS NOT NULL AND a.child_json<>'' ORDER BY t.task_id,a.ordinal`, string(run))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var task, attempt, origin, receipt, raw string
		if err = rows.Scan(&task, &attempt, &origin, &receipt, &raw); err != nil {
			return nil, err
		}
		var admission seam.ChildAdmission
		if json.Unmarshal([]byte(raw), &admission) != nil || admission.WorkOriginID != seam.OpaqueID(origin) || admission.ReceiptID != seam.OpaqueID(receipt) || admission.Child.ConversationID == "" {
			return nil, invalid("artifact_transcript_admission", "The exact retained worker admission is malformed.")
		}
		var workerPrincipal string
		if err = q.QueryRow(ctx, `SELECT principal_id FROM work_origins WHERE work_origin_id=?`, origin).Scan(&workerPrincipal); err != nil || workerPrincipal != principal {
			return nil, invalid("artifact_transcript_principal", "The exact worker origin belongs to another run principal.")
		}
		_, found, qualifyErr := readDAGInvocationTx(ctx, s.conversations, q, seam.OpaqueID(origin), "")
		if qualifyErr != nil || !found {
			return nil, invalid("artifact_transcript_chain", "The retained worker invocation chain does not match its Jobs attempt.")
		}
		invocations, queryErr := q.Query(ctx, `SELECT operation_id FROM (
			SELECT operation_id,1 AS sequence FROM work_invocations WHERE work_origin_id=?
			UNION ALL SELECT operation_id,sequence FROM work_continuation_invocations WHERE work_origin_id=?
		) ORDER BY sequence`, origin, origin)
		if queryErr != nil {
			return nil, queryErr
		}
		first := true
		for invocations.Next() {
			var operation string
			if queryErr = invocations.Scan(&operation); queryErr != nil {
				break
			}
			qualified, exactFound, exactErr := readDAGInvocationTx(ctx, s.conversations, q, seam.OpaqueID(origin), seam.OpaqueID(operation))
			if exactErr != nil || !exactFound || (first && qualified.Invocation.Accepted.ConversationID != admission.Child.ConversationID) {
				queryErr = invalid("artifact_transcript_invocation", "A retained invocation is not qualified for its exact Jobs attempt.")
				break
			}
			accepted := qualified.Invocation.Accepted
			out = append(out, seam.RunTranscriptTarget{RunID: run, TaskID: seam.OpaqueID(task), AttemptID: seam.OpaqueID(attempt), WorkOriginID: seam.OpaqueID(origin), OperationID: accepted.OperationID,
				ConversationID: accepted.ConversationID, StandingAgentID: accepted.StandingAgentID, HeadID: accepted.ConversationHeadID, Generation: accepted.ExpectedConversationGeneration, Sequence: qualified.Invocation.Sequence})
			first = false
		}
		if queryErr == nil {
			queryErr = invocations.Err()
		}
		invocations.Close()
		if queryErr != nil {
			return nil, queryErr
		}
		if first {
			return nil, invalid("artifact_transcript_missing", "The retained worker has no accepted invocation.")
		}
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// ValidateRunTranscriptTargetTx rechecks every target coordinate in the same
// writer that records a transcript version.
func (s *Store) ValidateRunTranscriptTargetTx(ctx context.Context, tx *ledger.WriteTx, target seam.RunTranscriptTarget) error {
	if tx == nil || !tx.BelongsTo(s.ledger) || target.RunID == "" || target.ConversationID == "" {
		return invalid("artifact_transcript_target", "The exact transcript target is incomplete.")
	}
	return s.validateTranscriptTargetWriteTx(ctx, tx, target)
}

func (s *Store) validateTranscriptTargetWriteTx(ctx context.Context, tx *ledger.WriteTx, target seam.RunTranscriptTarget) error {
	var principal, parent, standing, head string
	var generation int
	if err := tx.QueryRow(ctx, `SELECT principal_id,parent_conversation_id,parent_standing_agent_id,parent_head_id,parent_generation FROM dag_runs WHERE run_id=?`, string(target.RunID)).Scan(&principal, &parent, &standing, &head, &generation); err != nil {
		return err
	}
	if target.AttemptID == "" {
		lineage, err := s.conversations.ReadInboxLineageWriteTx(ctx, tx, seam.ConversationCoordinate{ConversationID: seam.OpaqueID(parent), StandingAgentID: seam.OpaqueID(standing), HeadID: seam.OpaqueID(head), Generation: generation})
		if err != nil {
			return err
		}
		for _, coordinate := range lineage {
			if coordinate.ConversationID == target.ConversationID && coordinate.StandingAgentID == target.StandingAgentID && coordinate.HeadID == target.HeadID && coordinate.Generation == target.Generation {
				return nil
			}
		}
		return invalid("artifact_transcript_parent_changed", "The exact retained parent transcript coordinate changed before export.")
	}
	targets, err := s.resolveRunTranscriptTargetsTx(ctx, tx, target.RunID)
	if err != nil {
		return err
	}
	for _, current := range targets {
		if current == target {
			return nil
		}
	}
	return invalid("artifact_transcript_target_changed", "The exact qualified transcript target changed before export.")
}

var _ interface {
	ResolveRunTranscriptTargets(context.Context, seam.OpaqueID) ([]seam.RunTranscriptTarget, error)
} = (*Store)(nil)
