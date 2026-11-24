package dag

import (
	"context"
	"crypto/sha256"
	"encoding/hex"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// MergeConflictNotification is the saved obligation to notify the exact run
// owner. Reading it never opens Git or takes the task admission lock.
type MergeConflictNotification struct {
	MergeConflictSnapshot
	TagOperationID seam.OpaqueID
	Binding        seam.WorkBindingIntent
	RouteModel     *seam.RouteModelCoordinate
}

func (key MergeConflictKey) NotificationID() seam.OpaqueID {
	digest := sha256.Sum256([]byte("dag.merge_conflict\x00" + string(key.RunID) + "\x00" + string(key.TaskID) + "\x00" + key.HoldID))
	return seam.OpaqueID(hex.EncodeToString(digest[:]))
}

func (s *Store) MergeConflictNotifications(ctx context.Context, runID seam.OpaqueID) ([]MergeConflictNotification, error) {
	var notifications []MergeConflictNotification
	err := s.admissionRead(ctx, runID, func(run *runDoc) error {
		if run.StopRequested {
			return nil
		}
		for _, task := range run.Tasks {
			conflict := task.MergeConflict
			if conflict == nil || !conflict.owesNotification(run) {
				continue
			}
			key := MergeConflictKey{RunID: runID, TaskID: task.ID, HoldID: conflict.ID}
			if _, err := activeMergeConflict(run, key); err != nil {
				continue
			}
			pair := conflict.heldStart()
			pair.Files = append([]string(nil), pair.Files...)
			pair.Prefix = nil
			notifications = append(notifications, MergeConflictNotification{
				MergeConflictSnapshot: MergeConflictSnapshot{MergeConflictKey: key,
					Owner: mergeConflictOwner(run), Base: conflict.Base, Pair: pair},
				TagOperationID: seam.OpaqueID(run.GoalTagOperationID), Binding: run.ParentBinding.Binding, RouteModel: cloneDAGRouteModel(run.ParentBinding.RouteModel),
			})
		}
		return nil
	})
	return notifications, err
}

func (s *Store) CheckMergeConflictNotification(ctx context.Context, key MergeConflictKey, owner MergeConflictOwner) error {
	return s.admissionRead(ctx, key.RunID, func(run *runDoc) error {
		task, err := qualifiedMergeConflict(run, key, owner)
		if err == nil && !task.MergeConflict.owesNotification(run) {
			return held("merge_conflict_notification_settled", "The merge conflict notification was already settled.")
		}
		return err
	})
}

// SettleMergeConflictNotification acknowledges the durable inbox handoff or
// withdrawal. Pending items keep their obligation through a host restart.
func (s *Store) SettleMergeConflictNotification(ctx context.Context, key MergeConflictKey, owner MergeConflictOwner, itemID seam.OpaqueID, disposition string) error {
	if itemID == "" || (disposition != "claimed" && disposition != "withdrawn") {
		return invalid("merge_conflict_notification_receipt", "A claimed or withdrawn inbox identity is required.")
	}
	saved := false
	err := s.admissionMutate(ctx, key.RunID, func(run *runDoc) error {
		task, err := qualifiedMergeConflict(run, key, owner)
		if err != nil {
			return err
		}
		if !task.MergeConflict.owesNotification(run) {
			return errNoChange
		}
		task.MergeConflict.NotificationOwed = false
		task.MergeConflict.NotificationSettledTag = run.GoalTagOperationID
		log := run.appendLog("merge_conflict_notification_settled", string(key.TaskID), "", disposition, "")
		log.CommandID, log.ReceiptID = string(key.NotificationID()), string(itemID)
		run.touch()
		saved = true
		return nil
	})
	if err == nil && saved {
		s.log.Info("DAG merge conflict notification settled", "module", "dag", "receipt", true, "run_id", key.RunID,
			"task_id", key.TaskID, "hold_id", key.HoldID, "wake_origin_id", itemID, "disposition", disposition)
	}
	return err
}

// Settlement by the submitting conversation does not discharge a later tag.
// The tag and hold in the run file are sufficient to recover that obligation.
func (c *mergeConflictDoc) owesNotification(run *runDoc) bool {
	return c.NotificationOwed || c.NotificationSettledTag != run.GoalTagOperationID
}
