package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// LoadContextCheckpoint returns the newest durable checkpoint whose source
// head is an ancestor coordinate of target and whose working source remains
// attributable to the exact operation that produced it.
func (s *Store) LoadContextCheckpoint(ctx context.Context, target seam.ContextCheckpointTarget) (*seam.ContextCheckpoint, error) {
	if s == nil || s.ledger == nil {
		return nil, errors.New("conversation: context checkpoint store is unavailable")
	}
	if !boundedIdentity(string(target.ConversationID), 512) || !boundedIdentity(string(target.HeadID), 512) ||
		!boundedIdentity(string(target.OperationID), 512) || target.Generation < 0 {
		return nil, admissionProtocol("context_checkpoint_target", "The checkpoint read target is invalid.")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Close()
	if err = validateCheckpointTarget(ctx, tx, target, false); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT checkpoint_id,conversation_id,covered_head_id,covered_generation,
		working_operation_id,covered_working_sequence,source_working_revision,source_digest,checkpoint_json,created_at
		FROM conversation_context_checkpoints WHERE conversation_id=? AND covered_generation<=?
		AND EXISTS(SELECT 1 FROM conversation_heads h WHERE h.conversation_id=conversation_context_checkpoints.conversation_id
			AND h.head_id=conversation_context_checkpoints.covered_head_id AND h.generation=conversation_context_checkpoints.covered_generation)
		ORDER BY covered_generation DESC,created_at DESC,checkpoint_id DESC`, string(target.ConversationID), target.Generation)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, conversation, head, workingOperation, digest, raw, created string
		var generation int
		var sequence, revision uint64
		if err = rows.Scan(&id, &conversation, &head, &generation, &workingOperation, &sequence, &revision, &digest, &raw, &created); err != nil {
			return nil, err
		}
		if len(raw) > maxJournalPayload {
			return nil, admissionProtocol("context_checkpoint_storage_bound", "A durable checkpoint exceeds its read bound.")
		}
		var cp seam.ContextCheckpoint
		if err = json.Unmarshal([]byte(raw), &cp); err != nil {
			return nil, admissionProtocol("context_checkpoint_decode", "A durable context checkpoint is malformed.")
		}
		if cp.ID != seam.OpaqueID(id) || cp.ConversationID != seam.OpaqueID(conversation) || cp.CoveredHeadID != seam.OpaqueID(head) ||
			cp.CoveredGeneration != generation || cp.WorkingOperationID != seam.OpaqueID(workingOperation) ||
			cp.CoveredWorkingSequence != sequence || cp.SourceWorkingRevision != revision || cp.SourceDigest != digest ||
			cp.CreatedAt.IsZero() || cp.CreatedAt.UTC().Format("2006-01-02T15:04:05.999999999Z07:00") != created ||
			strings.TrimSpace(cp.Summary) == "" || len(cp.Summary) > maxContextCheckpointSummary || !boundedIdentity(cp.SourceDigest, 512) ||
			!boundedIdentity(string(cp.CreatedByOperationID), 512) {
			return nil, admissionProtocol("context_checkpoint_integrity", "A durable context checkpoint does not match its immutable index or bounds.")
		}
		creatorMatches, e := checkpointCreatorMatches(ctx, tx, cp)
		if e != nil {
			return nil, e
		}
		if !creatorMatches {
			return nil, admissionProtocol("context_checkpoint_creator", "A durable checkpoint does not match its accepted creator operation.")
		}
		if cp.WorkingOperationID != "" && cp.CoveredWorkingSequence > cp.SourceWorkingRevision {
			return nil, admissionProtocol("context_checkpoint_working_integrity", "A durable checkpoint has an invalid working-turn boundary.")
		}
		if cp.WorkingOperationID != "" && cp.WorkingOperationID != target.OperationID {
			committed, e := checkpointOperationCommitted(ctx, tx, cp.ConversationID, cp.WorkingOperationID)
			if e != nil {
				return nil, e
			}
			if !committed {
				continue
			}
		}
		return &cp, nil
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return nil, nil
}

func checkpointCreatorMatches(ctx context.Context, q catalogReader, cp seam.ContextCheckpoint) (bool, error) {
	var conversation, head, raw string
	var generation int
	err := q.QueryRow(ctx, `SELECT conversation_id,expected_head_id,expected_generation,accepted_json
		FROM dispatch_intents WHERE operation_id=?`, string(cp.CreatedByOperationID)).Scan(&conversation, &head, &generation, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if len(raw) > maxJournalPayload {
		return false, nil
	}
	var accepted seam.Accepted
	if json.Unmarshal([]byte(raw), &accepted) != nil || accepted.State != seam.AcceptanceAccepted ||
		accepted.OperationID != cp.CreatedByOperationID || accepted.ConversationID != cp.ConversationID {
		return false, nil
	}
	return conversation == string(cp.ConversationID) && head == string(cp.CoveredHeadID) && generation == cp.CoveredGeneration, nil
}

func checkpointOperationCommitted(ctx context.Context, q catalogReader, conversationID, operationID seam.OpaqueID) (bool, error) {
	var count int
	err := q.QueryRow(ctx, `SELECT count(*) FROM operations o JOIN dispatch_intents d ON d.operation_id=o.operation_id
		JOIN conversation_heads h ON h.conversation_id=o.conversation_id AND h.message_id=o.message_id
		WHERE o.operation_id=? AND o.conversation_id=? AND h.generation=d.expected_generation+1`,
		string(operationID), string(conversationID)).Scan(&count)
	if err != nil {
		return false, fmt.Errorf("conversation: qualify committed checkpoint source: %w", err)
	}
	return count == 1, nil
}
