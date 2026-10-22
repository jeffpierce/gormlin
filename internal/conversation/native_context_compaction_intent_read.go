package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) LoadUnresolvedNativeContextCompaction(ctx context.Context, target seam.ContextCheckpointTarget, sourceReceipt seam.OpaqueID) (*seam.NativeContextCompactionRecord, error) {
	if s == nil || s.ledger == nil {
		return nil, errors.New("conversation: native context compaction store is unavailable")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Close()
	if err = validateNativeCompactionTarget(ctx, tx, target, true); err != nil {
		return nil, err
	}
	var raw, state, causeRaw, created, updated string
	err = tx.QueryRow(ctx, `SELECT intent_json,state,COALESCE(cause_json,''),created_at,updated_at
		FROM conversation_native_context_compaction_intents WHERE conversation_id=? AND head_id=? AND generation=? AND source_receipt_id=? AND state IN ('pending','unknown')`,
		string(target.ConversationID), string(target.HeadID), target.Generation, string(sourceReceipt)).
		Scan(&raw, &state, &causeRaw, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if len(raw) > maxNativeContextCheckpointJSON {
		return nil, admissionProtocol("native_compaction_intent_storage_bound", "The retained native compaction intent exceeds its storage bound.")
	}
	var intent seam.NativeContextCompactionIntent
	if json.Unmarshal([]byte(raw), &intent) != nil || intent.Target.ConversationID != target.ConversationID ||
		intent.Target.HeadID != target.HeadID || intent.Target.Generation != target.Generation || intent.Decision.SourceReceipt != sourceReceipt {
		return nil, admissionProtocol("native_compaction_intent_integrity", "The retained native compaction intent does not match its source head.")
	}
	var cause *seam.UnderlyingCause
	if causeRaw != "" {
		var decoded seam.UnderlyingCause
		if len(causeRaw) > 4096 || json.Unmarshal([]byte(causeRaw), &decoded) != nil || validateCompactionCause(&decoded) != nil {
			return nil, admissionProtocol("native_compaction_cause_integrity", "The retained native compaction cause is invalid.")
		}
		cause = &decoded
	}
	createdAt, err := time.Parse(time.RFC3339Nano, created)
	if err != nil || !intent.CreatedAt.Equal(createdAt) {
		return nil, admissionProtocol("native_compaction_intent_time", "The retained native compaction intent timestamp is invalid.")
	}
	updatedAt, err := time.Parse(time.RFC3339Nano, updated)
	if err != nil {
		return nil, admissionProtocol("native_compaction_outcome_time", "The retained native compaction outcome timestamp is invalid.")
	}
	return &seam.NativeContextCompactionRecord{Intent: intent, State: state, Cause: cause, UpdatedAt: updatedAt}, nil
}

// validateNativeCompactionTarget keeps the accepted head and operation exact,
// while allowing live steering to append after the provider RPC was issued.
// The caller's WorkingRevision remains durable intent provenance; it is not a
// prerequisite for retaining an already-correlated provider side effect.
func validateNativeCompactionTarget(ctx context.Context, q catalogReader, target seam.ContextCheckpointTarget, requireLatest bool) error {
	var latest uint64
	if err := q.QueryRow(ctx, `SELECT COALESCE(MAX(sequence),0) FROM live_control_working_turns WHERE operation_id=?`,
		string(target.OperationID)).Scan(&latest); err != nil {
		return err
	}
	current := target
	current.WorkingRevision = latest
	return validateCheckpointTarget(ctx, q, current, requireLatest)
}

func sameIntentTarget(a, b seam.ContextCheckpointTarget) bool {
	return a.ConversationID == b.ConversationID && a.HeadID == b.HeadID && a.Generation == b.Generation &&
		a.OperationID == b.OperationID && a.WorkingRevision == b.WorkingRevision
}

func boundedCompactionCause(cause *seam.UnderlyingCause) (string, error) {
	if cause == nil || validateCompactionCause(cause) != nil {
		return "", admissionProtocol("native_compaction_cause", "The native compaction outcome cause is invalid.")
	}
	raw, err := json.Marshal(cause)
	if err != nil || len(raw) > 4096 {
		return "", admissionProtocol("native_compaction_cause_bound", "The native compaction outcome cause exceeds its storage bound.")
	}
	return string(raw), nil
}

func validateCompactionCause(cause *seam.UnderlyingCause) error {
	if cause == nil || !causeToken(cause.Source, 128) || !causeToken(cause.Type, 128) || len(cause.Message) > 256 ||
		len(cause.ProviderStatus) > 64 || len(cause.ProviderRequestID) > 256 || len(cause.CauseChain) > 4 {
		return errors.New("invalid native compaction cause")
	}
	for _, item := range cause.CauseChain {
		if len(item) > 128 {
			return errors.New("native compaction cause chain exceeds bound")
		}
	}
	return nil
}

func causeToken(value string, limit int) bool {
	return value != "" && len(value) <= limit && strings.TrimSpace(value) == value
}
