package goals

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) ApplyGoal(ctx context.Context, command seam.GoalCommand, caller seam.GoalCommandContext) (result seam.GoalReceipt, resultErr error) {
	defer func() {
		if resultErr != nil {
			s.logApply(seam.GoalReceipt{GoalID: command.GoalID, CommandID: command.CommandID,
				Action: command.Action, Actor: caller.Actor, SourceOperation: caller.SourceOperationID}, "failed", resultErr)
		}
	}()
	if s == nil || s.ledger == nil {
		return seam.GoalReceipt{}, fmt.Errorf("goals: authority unavailable")
	}
	if err := validateCommand(command, caller); err != nil {
		return seam.GoalReceipt{}, err
	}
	if err := validatePayload(command); err != nil {
		return seam.GoalReceipt{}, err
	}
	digest, err := goalCommandDigest(command, caller)
	if err != nil {
		return seam.GoalReceipt{}, err
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return seam.GoalReceipt{}, err
	}
	defer tx.Rollback()
	var oldDigest, oldReceipt string
	err = tx.QueryRow(ctx, `SELECT digest,receipt_json FROM goal_commands WHERE command_id=?`, string(command.CommandID)).Scan(&oldDigest, &oldReceipt)
	if err == nil {
		if oldDigest != digest {
			return seam.GoalReceipt{}, fmt.Errorf("goals: command id was already used for different content")
		}
		var receipt seam.GoalReceipt
		if err = json.Unmarshal([]byte(oldReceipt), &receipt); err != nil {
			return seam.GoalReceipt{}, err
		}
		return receipt, nil
	}
	if err != sql.ErrNoRows {
		return seam.GoalReceipt{}, err
	}
	now := time.Now().UTC()
	stamp := now.Format(time.RFC3339Nano)
	goalID := command.GoalID
	var spec seam.GoalSpec
	var state seam.GoalState
	var revision uint64
	var blocker string
	var created string
	var createdSpecJSON string
	if command.Action == seam.GoalCreate {
		if command.Spec == nil {
			return seam.GoalReceipt{}, fmt.Errorf("goals: create requires a full specification")
		}
		if goalID != "" {
			return seam.GoalReceipt{}, fmt.Errorf("goals: goal id is host-minted")
		}
		spec = *command.Spec
		if err = validateSpec(spec, caller.PrincipalID); err != nil {
			return seam.GoalReceipt{}, err
		}
		normalizeSpecTarget(&spec, caller.PrincipalID)
		if goalID == "" {
			goalID = seam.NewOpaqueID()
		}
		state, revision, created = seam.GoalActive, 1, stamp
		original, _ := json.Marshal(spec.Target.Original)
		spec.Target.Current = spec.Target.Original
		spec.Target.SuccessorLinks = []seam.GoalTargetSuccessor{}
		spec.Target.ChainState = "original"
		spec.Target.ChainReason = ""
		spec.Target.PrincipalID = caller.PrincipalID
		specJSON, _ := json.Marshal(spec)
		_, err = tx.Exec(ctx, `INSERT INTO goals(goal_id,principal_id,standing_agent_id,original_target_json,spec_json,state,blocker_json,revision,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?)`, string(goalID), string(caller.PrincipalID), string(spec.Target.StandingAgentID), string(original), string(specJSON), string(state), "", revision, stamp, stamp)
		if err != nil {
			return seam.GoalReceipt{}, err
		}
	} else {
		if goalID == "" {
			return seam.GoalReceipt{}, fmt.Errorf("goals: goal id is required")
		}
		if err = tx.QueryRow(ctx, `SELECT spec_json,state,blocker_json,revision,created_at FROM goals WHERE goal_id=? AND principal_id=?`, string(goalID), string(caller.PrincipalID)).Scan(&createdSpecJSON, &state, &blocker, &revision, &created); err != nil {
			return seam.GoalReceipt{}, err
		}
		if err = json.Unmarshal([]byte(createdSpecJSON), &spec); err != nil {
			return seam.GoalReceipt{}, err
		}
		if command.Spec != nil {
			if err = validateSpec(*command.Spec, caller.PrincipalID); err != nil {
				return seam.GoalReceipt{}, err
			}
			if command.Action == seam.GoalRevise && (command.Spec.Target.StandingAgentID != spec.Target.StandingAgentID || command.Spec.Target.Original != spec.Target.Original) {
				return seam.GoalReceipt{}, fmt.Errorf("goals: revision cannot change the original target")
			}
			spec = *command.Spec
			normalizeSpecTarget(&spec, caller.PrincipalID)
		}
		revision++
		state, blocker, err = applyState(command, state, blocker)
		if err != nil {
			return seam.GoalReceipt{}, err
		}
	}
	if command.Progress != nil {
		if strings.TrimSpace(command.Progress.Summary) == "" {
			return seam.GoalReceipt{}, fmt.Errorf("goals: progress needs a concrete summary")
		}
		progress := *command.Progress
		progress.ReportedAt = now
		command.Progress = &progress
	}
	if command.Action == seam.GoalProgressAction && command.Progress == nil {
		return seam.GoalReceipt{}, fmt.Errorf("goals: progress action needs progress content")
	}
	if command.Action == seam.GoalRevise && command.Spec == nil {
		return seam.GoalReceipt{}, fmt.Errorf("goals: revise needs a full specification")
	}
	if command.Action == seam.GoalComplete && (command.Completion == nil || strings.TrimSpace(command.Completion.Summary) == "") {
		return seam.GoalReceipt{}, fmt.Errorf("goals: completion needs a concrete result summary")
	}
	specJSON, _ := json.Marshal(spec)
	blockerJSON := blocker
	if command.Action == seam.GoalCreate {
		blockerJSON = ""
	}
	if command.Action != seam.GoalCreate {
		if _, err = tx.Exec(ctx, `UPDATE goals SET spec_json=?,state=?,blocker_json=?,revision=?,updated_at=? WHERE goal_id=? AND principal_id=?`, string(specJSON), string(state), blockerJSON, revision, stamp, string(goalID), string(caller.PrincipalID)); err != nil {
			return seam.GoalReceipt{}, err
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE goals_meta SET revision=revision+1 WHERE singleton=1`); err != nil {
		return seam.GoalReceipt{}, err
	}
	var originalJSON string
	if err = tx.QueryRow(ctx, `SELECT original_target_json FROM goals WHERE goal_id=?`, string(goalID)).Scan(&originalJSON); err != nil {
		return seam.GoalReceipt{}, err
	}
	var original seam.ConversationCoordinate
	if err = json.Unmarshal([]byte(originalJSON), &original); err != nil {
		return seam.GoalReceipt{}, err
	}
	refs := append([]seam.GoalOperationReference(nil), caller.ActiveOperations...)
	if command.Action == seam.GoalStop {
		// Capture primary scopes under the same writer transaction as the
		// lifecycle change, closing the read-before-stop admission race.
		refs, err = appendCapturedPrimaryOperations(ctx, tx, goalID, caller.PrincipalID, refs)
		if err != nil {
			return seam.GoalReceipt{}, err
		}
	}
	children := append([]seam.GoalChildOriginReference(nil), caller.ChildOriginRefs...)
	receipt := seam.GoalReceipt{ReceiptID: seam.NewOpaqueID(), CommandID: command.CommandID, GoalID: goalID, Revision: revision, State: state, Action: command.Action, Actor: caller.Actor, SourceOperation: caller.SourceOperationID, SourceConversation: caller.SourceConversationID, SourceHumanMessage: caller.SourceHumanMessageID, ObservedGoalRevision: command.GoalRevision, CreatedAt: now, OperationRefs: refs, Cancellation: "not_requested", Completion: command.Completion, Blocker: command.Blocker}
	if command.Action == seam.GoalStop {
		receipt.Cancellation = "cancellation_dispatch_pending"
		receipt.ChildOriginRefs = children
	}
	data, _ := json.Marshal(receipt)
	if _, err = tx.Exec(ctx, `INSERT INTO goal_commands(command_id,digest,goal_id,receipt_id,receipt_json,created_at) VALUES(?,?,?,?,?,?)`, string(command.CommandID), digest, string(goalID), string(receipt.ReceiptID), string(data), stamp); err != nil {
		return seam.GoalReceipt{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO goal_revisions(goal_id,revision,command_id,spec_json,state,created_at) VALUES(?,?,?,?,?,?)`, string(goalID), revision, string(command.CommandID), string(specJSON), string(state), stamp); err != nil {
		return seam.GoalReceipt{}, err
	}
	if command.Progress != nil {
		raw, _ := json.Marshal(command.Progress)
		if _, err = tx.Exec(ctx, `INSERT INTO goal_progress(goal_id,revision,command_id,progress_json,created_at) VALUES(?,?,?,?,?)`, string(goalID), revision, string(command.CommandID), string(raw), stamp); err != nil {
			return seam.GoalReceipt{}, err
		}
	}
	if command.Action == seam.GoalStop {
		for _, ref := range refs {
			if ref.OperationID != "" {
				_, err = tx.Exec(ctx, `INSERT OR IGNORE INTO goal_cancellation_observations(goal_id,operation_id,state,cause,observed_at) VALUES(?,?,?,?,?)`, string(goalID), string(ref.OperationID), "dispatch_pending", "", stamp)
				if err != nil {
					return seam.GoalReceipt{}, err
				}
			}
		}
	}
	if err = tx.Commit(); err != nil {
		return seam.GoalReceipt{}, err
	}
	s.logApply(receipt, "applied", nil)
	return receipt, nil
}

func appendCapturedPrimaryOperations(ctx context.Context, tx *ledger.WriteTx, goalID, principalID seam.OpaqueID, refs []seam.GoalOperationReference) ([]seam.GoalOperationReference, error) {
	rows, err := tx.Query(ctx, `SELECT operation_id FROM goal_operation_snapshots
WHERE goal_id=? AND principal_id=? AND work_role='primary'
ORDER BY captured_at,operation_id`, string(goalID), string(principalID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var operation string
		if err = rows.Scan(&operation); err != nil {
			return nil, err
		}
		found := false
		for i := range refs {
			if refs[i].OperationID == seam.OpaqueID(operation) {
				refs[i].Role, refs[i].WorkOriginID = "primary", ""
				found = true
				break
			}
		}
		if !found {
			refs = append(refs, seam.GoalOperationReference{OperationID: seam.OpaqueID(operation), Role: "primary"})
		}
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return refs, nil
}
