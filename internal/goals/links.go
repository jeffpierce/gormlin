package goals

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) RecordGoalContinuationAdmission(ctx context.Context, admission seam.GoalContinuationAdmission) error {
	if admission.GoalID == "" || admission.DecisionID == "" || admission.InboxItemID == "" || admission.OperationID == "" || admission.ReceiptID == "" {
		return fmt.Errorf("goals: continuation admission needs exact inbox, operation, and receipt references")
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var raw string
	if err = tx.QueryRow(ctx, `SELECT decision_json FROM goal_continuation_decisions WHERE decision_id=? AND goal_id=?`, string(admission.DecisionID), string(admission.GoalID)).Scan(&raw); err != nil {
		return err
	}
	var d seam.GoalContinuationDecision
	if err = json.Unmarshal([]byte(raw), &d); err != nil {
		return err
	}
	if d.ContinuationCommand == "" && d.Outcome != seam.GoalBoundaryJoinInbox {
		return fmt.Errorf("goals: this decision did not authorize a continuation")
	}
	if d.Outcome == seam.GoalBoundaryJoinInbox {
		found := false
		for _, id := range d.ExistingInboxItems {
			if id == admission.InboxItemID {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("goals: join admission does not reference an observed inbox item")
		}
	} else {
		var bound string
		if err = tx.QueryRow(ctx, `SELECT inbox_item_id FROM goal_continuation_inbox_bindings WHERE decision_id=? AND goal_id=?`, string(admission.DecisionID), string(admission.GoalID)).Scan(&bound); err != nil {
			return err
		}
		if bound != string(admission.InboxItemID) {
			return fmt.Errorf("goals: accepted inbox item differs from durable pre-dispatch binding")
		}
	}
	var snapshotGoal string
	var snapshotRevision uint64
	err = tx.QueryRow(ctx, `SELECT goal_id,goal_revision FROM goal_operation_snapshots WHERE operation_id=?`, string(admission.OperationID)).Scan(&snapshotGoal, &snapshotRevision)
	if err == sql.ErrNoRows {
		if d.Outcome != seam.GoalBoundaryJoinInbox && d.Outcome != seam.GoalBoundaryContinueReady {
			return fmt.Errorf("goals: accepted operation has no matching goal snapshot or eligible inbox join")
		}
		if admission.GoalRevision != 0 {
			var valid bool
			var selectionErr error
			if d.Outcome == seam.GoalBoundaryContinueReady {
				valid, selectionErr = validMultiGoalJoinAdmission(ctx, tx, d, admission)
			} else {
				valid, selectionErr = validJoinedOperationAdmission(ctx, tx, d, admission)
			}
			if selectionErr != nil {
				return selectionErr
			}
			if !valid {
				return fmt.Errorf("goals: joined operation has no matching snapshot, validated command receipt, or explicit multi-goal selection")
			}
		}
	} else if err != nil {
		return err
	} else if snapshotGoal != string(admission.GoalID) || snapshotRevision != admission.GoalRevision {
		return fmt.Errorf("goals: accepted operation snapshot attribution does not match admission")
	}
	if d.Admission != nil {
		if *d.Admission == admission {
			return tx.Commit()
		}
		return fmt.Errorf("goals: continuation decision already has a different admission")
	}
	if err == sql.ErrNoRows {
		var state seam.GoalState
		if err = tx.QueryRow(ctx, `SELECT state FROM goals WHERE goal_id=?`, string(admission.GoalID)).Scan(&state); err != nil {
			return err
		}
		if state != seam.GoalActive {
			if err = tx.Commit(); err != nil {
				return err
			}
			s.logEvent("goal control admission superseded before capture", "goal_id", admission.GoalID,
				"goal_revision", admission.GoalRevision, "decision_id", admission.DecisionID,
				"operation_id", admission.OperationID, "state", state)
			return nil
		}
	}
	d.Admission = &admission
	updated, _ := json.Marshal(d)
	if _, err = tx.Exec(ctx, `UPDATE goal_continuation_decisions SET decision_json=? WHERE decision_id=?`, string(updated), string(admission.DecisionID)); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) AttributeUsageAttempt(ctx context.Context, goalID seam.OpaqueID, revision uint64, attempt seam.OpaqueID, role string) error {
	if goalID == "" || attempt == "" || (role != "primary" && role != "delegated") {
		return fmt.Errorf("goals: exact goal, attempt, and supported work role required")
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = tx.QueryRow(ctx, `SELECT 1 FROM goal_revisions WHERE goal_id=? AND revision=?`, string(goalID), revision).Scan(new(int)); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT OR IGNORE INTO goal_usage_memberships(attempt_id,goal_id,goal_revision,work_role,linked_at) VALUES(?,?,?,?,?)`, string(attempt), string(goalID), revision, role, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		return err
	}
	var gotGoal, gotRole string
	var gotRev uint64
	if err = tx.QueryRow(ctx, `SELECT goal_id,goal_revision,work_role FROM goal_usage_memberships WHERE attempt_id=?`, string(attempt)).Scan(&gotGoal, &gotRev, &gotRole); err != nil {
		return err
	}
	if gotGoal != string(goalID) || gotRev != revision || gotRole != role {
		if _, err = tx.Exec(ctx, `INSERT OR IGNORE INTO goal_usage_unallocated(goal_id,attempt_id,reason,observed_at) VALUES(?,?,?,?)`, string(goalID), string(attempt), "attempt already has another explicit goal attribution", time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
		return fmt.Errorf("goals: usage attempt already has a different explicit goal attribution; it remains unallocated here")
	}
	return tx.Commit()
}

func (s *Store) LinkGoalChildOrigin(ctx context.Context, goalID seam.OpaqueID, revision uint64, origin seam.OpaqueID) error {
	if goalID == "" || origin == "" {
		return fmt.Errorf("goals: exact goal and child work origin required")
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = tx.QueryRow(ctx, `SELECT 1 FROM goal_revisions WHERE goal_id=? AND revision=?`, string(goalID), revision).Scan(new(int)); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT OR IGNORE INTO goal_child_origins(work_origin_id,goal_id,goal_revision,state,linked_at) VALUES(?,?,?,'outstanding',?)`, string(origin), string(goalID), revision, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		return err
	}
	var got string
	if err = tx.QueryRow(ctx, `SELECT goal_id FROM goal_child_origins WHERE work_origin_id=?`, string(origin)).Scan(&got); err != nil {
		return err
	}
	if got != string(goalID) {
		return fmt.Errorf("goals: child work origin already belongs to another goal")
	}
	return tx.Commit()
}

// LinkGoalChildOriginTx binds an admitted child work origin to the exact
// parent provider operation snapshot in the same transaction as child admission.
func (s *Store) LinkGoalChildOriginTx(ctx context.Context, tx *ledger.WriteTx, parentOperationID, origin seam.OpaqueID) (seam.GoalExecutionSnapshot, bool, error) {
	if tx == nil || !tx.BelongsTo(s.ledger) || parentOperationID == "" || origin == "" {
		return seam.GoalExecutionSnapshot{}, false, fmt.Errorf("goals: live owned transaction and exact parent operation and child origin required")
	}
	parent, found, err := readExecutionSnapshot(ctx, tx, parentOperationID)
	if err != nil {
		return seam.GoalExecutionSnapshot{}, false, err
	}
	if !found {
		if _, selected, e := readExecutionSelection(ctx, tx, parentOperationID); e != nil {
			return seam.GoalExecutionSnapshot{}, false, e
		} else if selected {
			return seam.GoalExecutionSnapshot{}, false, nil
		}
		return seam.GoalExecutionSnapshot{}, false, fmt.Errorf("goals: parent operation has no durable goal selection result")
	}
	if parent.WorkRole != "primary" && parent.WorkRole != "delegated" {
		return seam.GoalExecutionSnapshot{}, false, fmt.Errorf("goals: parent snapshot has unsupported work role")
	}
	_, err = tx.Exec(ctx, `INSERT OR IGNORE INTO goal_child_origins(work_origin_id,goal_id,goal_revision,parent_operation_id,state,linked_at) VALUES(?,?,?,?, 'outstanding',?)`, string(origin), string(parent.GoalID), parent.GoalRevision, string(parentOperationID), time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return seam.GoalExecutionSnapshot{}, false, err
	}
	var goal, parentOp string
	var revision uint64
	if err = tx.QueryRow(ctx, `SELECT goal_id,goal_revision,parent_operation_id FROM goal_child_origins WHERE work_origin_id=?`, string(origin)).Scan(&goal, &revision, &parentOp); err != nil {
		return seam.GoalExecutionSnapshot{}, false, err
	}
	if goal != string(parent.GoalID) || revision != parent.GoalRevision || parentOp != string(parentOperationID) {
		return seam.GoalExecutionSnapshot{}, false, fmt.Errorf("goals: child origin already has different immutable goal provenance")
	}
	return parent, true, nil
}

func (s *Store) RecordGoalChildOriginOutcome(ctx context.Context, goalID, origin seam.OpaqueID, state string, observed time.Time) error {
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = s.RecordGoalChildOriginOutcomeTx(ctx, tx, goalID, origin, state, observed); err != nil {
		return err
	}
	return tx.Commit()
}

// RecordGoalChildOriginOutcomeTx joins exact terminal child evidence into a
// caller-owned publication writer so the inbox wake and origin settlement are
// visible atomically.
func (s *Store) RecordGoalChildOriginOutcomeTx(ctx context.Context, tx *ledger.WriteTx, goalID, origin seam.OpaqueID, state string, observed time.Time) error {
	if goalID == "" || origin == "" || (state != "completed" && state != "failed" && state != "canceled" && state != "settled") {
		return fmt.Errorf("goals: exact child origin and observed terminal state required")
	}
	if tx == nil || !tx.BelongsTo(s.ledger) {
		return fmt.Errorf("goals: child origin transaction belongs to another ledger")
	}
	if observed.IsZero() {
		observed = time.Now().UTC()
	}
	result, err := tx.Exec(ctx, `UPDATE goal_child_origins SET state=?,observed_at=? WHERE work_origin_id=? AND goal_id=? AND state='outstanding'`, state, observed.UTC().Format(time.RFC3339Nano), string(origin), string(goalID))
	if err != nil {
		return err
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if changed == 0 {
		var existing string
		if err = tx.QueryRow(ctx, `SELECT state FROM goal_child_origins WHERE work_origin_id=? AND goal_id=?`, string(origin), string(goalID)).Scan(&existing); err != nil {
			return err
		}
		if existing != state {
			return fmt.Errorf("goals: child origin already has a different terminal observation")
		}
	}
	return nil
}

func (s *Store) RecordGoalCancellation(ctx context.Context, observation seam.GoalCancellationObservation) error {
	if observation.GoalID == "" || observation.OperationID == "" || observation.State == "" {
		return fmt.Errorf("goals: exact goal, operation, and observed cancellation state required")
	}
	if observation.ObservedAt.IsZero() {
		observation.ObservedAt = time.Now().UTC()
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var oldState, oldCause string
	err = tx.QueryRow(ctx, `SELECT state,cause FROM goal_cancellation_observations WHERE goal_id=? AND operation_id=?`, string(observation.GoalID), string(observation.OperationID)).Scan(&oldState, &oldCause)
	if err == nil {
		if oldState == observation.State && oldCause == observation.Cause {
			return tx.Commit()
		}
		if oldState != "dispatch_pending" && oldState != "requested" {
			return fmt.Errorf("goals: cancellation observation already has a terminal result")
		}
	}
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO goal_cancellation_observations(goal_id,operation_id,state,cause,observed_at) VALUES(?,?,?,?,?) ON CONFLICT(goal_id,operation_id) DO UPDATE SET state=excluded.state,cause=excluded.cause,observed_at=excluded.observed_at`, string(observation.GoalID), string(observation.OperationID), observation.State, observation.Cause, observation.ObservedAt.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return err
	}
	return tx.Commit()
}

func appendUniqueID(items []seam.OpaqueID, id seam.OpaqueID) []seam.OpaqueID {
	for _, item := range items {
		if item == id {
			return items
		}
	}
	return append(items, id)
}

var _ seam.GoalContinuationAuthority = (*Store)(nil)
var _ seam.GoalUsageMembershipWriter = (*Store)(nil)
var _ seam.GoalCancellationObserver = (*Store)(nil)
