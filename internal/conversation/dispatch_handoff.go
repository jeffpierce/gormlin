package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type dispatchHandoff struct {
	state, cause, compactionState, providerAttemptState string
	attempt                                             seam.OpaqueID
	possibleEffect                                      bool
}

// One handoff decision serves interrupted settlement, inbox recovery and legacy
// adoption. possibleEffect records evidence, not the inbox disposition alone.
// Native compaction precedes normal usage admission: its durable intent is
// possible-issued evidence even when there is no usage attempt to consult.
func dispatchHandoffTx(ctx context.Context, tx *ledger.WriteTx, operation, attempt seam.OpaqueID) (result dispatchHandoff, err error) {
	result = dispatchHandoff{state: "pending", cause: "recovered_before_provider_handoff", attempt: attempt}
	found := false
	query := `SELECT attempt_id,projection_json FROM usage_attempts WHERE operation_id=?`
	args := []any{operation}
	if attempt != "" {
		query += " AND attempt_id=?"
		args = append(args, attempt)
	}
	rows, err := tx.Query(ctx, query, args...)
	if err != nil {
		return result, err
	}
	for rows.Next() {
		found = true
		var raw string
		var actualID seam.OpaqueID
		if err = rows.Scan(&actualID, &raw); err != nil {
			rows.Close()
			return
		}
		var view seam.UsageAttemptView
		if err = json.Unmarshal([]byte(raw), &view); err != nil {
			rows.Close()
			return
		}
		if view.Attribution.AttemptID != actualID || view.Attribution.OperationID != operation {
			rows.Close()
			err = admissionProtocol("inbox_usage_association", "The retained usage markers do not belong to the original operation.")
			return
		}
		if view.DispatchedAt != nil {
			result.possibleEffect = true
			result.state, result.cause, result.attempt = "delivered", "dispatch_observed_during_recovery", view.Attribution.AttemptID
		} else if result.state != "delivered" && view.EffectAt != nil {
			result.possibleEffect = true
			result.state, result.cause, result.attempt = "failed", "provider_handoff_uncertain", view.Attribution.AttemptID
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return
	}
	if attempt != "" && !found {
		// A retained association with missing evidence cannot prove no handoff.
		// Keep its known partial work as well as preventing inbox replay.
		result.possibleEffect = true
		result.state, result.cause = "failed", "provider_handoff_uncertain"
	}
	err = tx.QueryRow(ctx, `SELECT state FROM provider_attempts WHERE operation_id=?`, operation).Scan(&result.providerAttemptState)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	} else if err != nil {
		return
	} else {
		result.possibleEffect = true
	}
	var active int
	var mode string
	err = tx.QueryRow(ctx, `SELECT active,COALESCE(json_extract(accepted_json,'$.selected_binding.execution_mode'),'')
		FROM dispatch_intents WHERE operation_id=?`, operation).Scan(&active, &mode)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
		if result.state == "pending" {
			result.state, result.cause = "failed", "provider_handoff_uncertain"
		}
	} else if err != nil {
		return
	}
	// Only a native accepted operation can create a native compaction intent.
	// Ordinary dispatch does not depend on the native-only table migration.
	if mode == string(seam.ExecutionModeNativeAgent) {
		err = tx.QueryRow(ctx, `SELECT state FROM conversation_native_context_compaction_intents WHERE operation_id=?`, operation).Scan(&result.compactionState)
		if errors.Is(err, sql.ErrNoRows) {
			err = nil
		} else if err != nil {
			return
		}
	}
	switch result.compactionState {
	case "", seam.NativeCompactionRefused:
	case seam.NativeCompactionPending, seam.NativeCompactionUnknown, seam.NativeCompactionConfirmed:
		result.possibleEffect = true
	default:
		err = admissionProtocol("inbox_compaction_outcome", "The retained native compaction outcome is invalid.")
		return
	}
	if result.possibleEffect && result.state == "pending" {
		result.state, result.cause = "failed", "provider_handoff_uncertain"
	}
	if result.state != "pending" {
		return
	}
	if active != 0 {
		result.state, result.cause = "preparing", "inbox_owner_unsettled"
	}
	return
}
