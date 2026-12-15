package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// settlePrepared is called with the job and store mutex held. The last
// prepared record either reached the atomic job-file anchor or did not; no
// later action may replace that anchor before this decision is recorded.
func (s *Store) settlePrepared(b body) error {
	var last actionJournalRecord
	err := s.withActions(b.Record.JobTarget, func(path string) error {
		var err error
		if err = s.recoverActionTail(path, b); err != nil {
			return err
		}
		last, err = lastActionRecord(path, b.Record.JobTarget, b.ActionAnchor != nil)
		if err != nil || last.Phase == "" || last.Phase == "prepared" {
			return err
		}
		// A journal append can succeed while its lookup index replacement fails.
		// Repair that one last append before any later action can be written.
		indexed, found, err := readActionIndex(path, b.Record.JobTarget, last.Action.Receipt.CommandID)
		if err != nil {
			// Only the job-file anchor can independently establish this last
			// projection without scanning earlier history under the job lock.
			if b.ActionAnchor != nil && (reflect.DeepEqual(*b.ActionAnchor, last.Action) ||
				(last.Phase == "progress" && sameRetainedProgress(*b.ActionAnchor, last.Action))) {
				if repairErr := repairActionIndex(path, last, err); repairErr == nil {
					s.actionMutationLog(slog.LevelWarn, "damaged job action index preserved and repaired", "job_id", b.Record.JobID, "command_id", last.Action.Receipt.CommandID)
					return nil
				}
			}
			// Preserve inaccessible evidence. Another command can still proceed;
			// lookup of this command must prove its identity outside the lock.
			s.actionMutationLog(slog.LevelWarn, "job action index unavailable", "job_id", b.Record.JobID, "command_id", last.Action.Receipt.CommandID, "cause", err.Error(), "effect", "exact lookup requires retained journal evidence")
			return nil
		}
		if found && reflect.DeepEqual(indexed, last) {
			return nil
		}
		return writeActionIndex(path, last)
	})
	if err != nil {
		return storeErr("read action journal", err)
	}
	if last.Phase != "prepared" {
		return nil
	}
	phase := "aborted"
	if b.ActionAnchor != nil && reflect.DeepEqual(*b.ActionAnchor, last.Action) {
		phase = "committed"
	}
	if err := s.appendAction(b.Record.JobTarget, phase, last.Action); err != nil {
		return err
	}
	s.actionMutationLog(slog.LevelInfo, "job action preparation reconciled", "receipt", true, "job_id", b.Record.JobID,
		"command_id", last.Action.Receipt.CommandID, "decision", phase)
	return nil
}

type actionIndexReadError struct{ cause error }

func (e *actionIndexReadError) Error() string {
	return fmt.Sprintf("action index unavailable: %v", e.cause)
}
func (e *actionIndexReadError) Unwrap() error { return e.cause }

// reconcileActionHistory settles one job's last prepared action. The caller
// must not hold s.mu.
func (s *Store) reconcileActionHistory(target seam.JobTarget) error {
	return s.reconcileActionHistoryContext(context.Background(), target)
}

func (s *Store) reconcileActionHistoryContext(ctx context.Context, target seam.JobTarget) error {
	finish, err := s.beginMutation(ctx, target.JobID)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer func() { actionScopeAppend(ctx, s.detachMutation(finish)...) }()
	b, err := s.loadRetained(target)
	if err != nil {
		return err
	}
	return s.settlePrepared(b)
}

// journalAction reports the latest committed projection and the most recent
// attempted admission. An aborted attempt still reserves its command content.
func (s *Store) journalAction(b body, command seam.OpaqueID) (seam.JobAction, bool, bool, error) {
	if err := s.settlePrepared(b); err != nil {
		return seam.JobAction{}, false, false, err
	}
	var found seam.JobAction
	var exists, committed bool
	err := s.withActions(b.Record.JobTarget, func(path string) error {
		row, ok, err := readActionIndex(path, b.Record.JobTarget, command)
		if err != nil || !ok {
			if err != nil {
				return &actionIndexReadError{cause: err}
			}
			return nil
		}
		found, exists = row.Action, true
		committed = row.Phase == "committed" || row.Phase == "progress"
		return nil
	})
	return found, exists, committed, storeErr("read action journal", err)
}

// commitAction first prepares the immutable identity, then atomically saves it
// with the intended job/waiter state, then records the commit. A failed final
// append is recoverable from ActionAnchor without repeating a process effect.
func (s *Store) commitAction(ctx context.Context, b *body, action seam.JobAction) error {
	// Reserve the complete intended anchor before preparing this new action.
	// Exact replay and independently authorized history repair have already
	// run at lookup; capacity refusal must not leave a new preparation behind.
	next := *b
	copy := action
	next.ActionAnchor = &copy
	job, err := jobFromBody(next)
	if err != nil {
		return err
	}
	if b.retained == nil {
		return jobErr(seam.CodeJobConflict, "the retained job for this control is unavailable")
	}
	reservation, waited, err := s.reserveControlWrite(ctx, *b.retained, job)
	s.logReserveWait(b.Record.JobID, action.Receipt.CommandID, waited)
	if err != nil {
		s.actionMutationLog(slog.LevelWarn, "job control write reservation unavailable", "job_id", b.Record.JobID,
			"command_id", action.Receipt.CommandID, "attempts", waited.attempts, "wait_ms", waited.waited.Milliseconds(),
			"cause", err.Error(), "effect", "control action was not prepared")
		overBound, writeRefused := filestore.WriteRefusal(err)
		switch {
		case writeRefused:
			// The job's file would be over the file bound with this control's receipt in it. Retrying cannot help, so
			// the reply carries the size and the bound; the job file's name and path stay in the log line above. It
			// says only what this store knows: the receipt was not saved. Whether the control itself took effect is
			// for its owner to say (a live stop is issued before its receipt is reserved).
			return &Error{Code: seam.CodeJobInvalid, Message: fmt.Sprintf("this control's receipt would make the job's file %d bytes, over the %d-byte file bound, so the receipt was not saved",
				overBound.Bytes, overBound.Bound), cause: err}
		case errors.Is(err, jobfiles.ErrControlReserveCapacity):
			return &Error{Code: seam.CodeJobConflict, Message: "Gormlin is still saving earlier stop and control requests; nothing was stopped or changed yet, try again in a moment", cause: err}
		case errors.Is(err, jobfiles.ErrFinalizationBusy) && ctx.Err() == nil:
			return &Error{Code: seam.CodeJobConflict, Message: "Gormlin could not save this control right now; nothing was stopped or changed yet, try again in a moment", cause: err}
		}
		return storeErr("reserve job control write", err)
	}
	var notify func()
	defer func() {
		// Return unused credit before this job's mutation admission is released,
		// so the job's next control never finds this one's reservation held.
		// Close also precedes observers, so a reentrant control can acquire it.
		reservation.Close()
		if notify != nil {
			s.afterMutation(notify)
		}
	}()
	if err := s.settlePrepared(*b); err != nil {
		return err
	}
	if err := s.appendAction(b.Record.JobTarget, "prepared", action); err != nil {
		return err
	}
	b.ActionAnchor = &copy
	if err := reservation.WriteDeferred(&notify); err != nil {
		return storeErr("write job file", err)
	}
	if err := s.appendAction(b.Record.JobTarget, "committed", action); err != nil {
		// The anchor and intended state are already saved. Return the actual
		// admission so its control worker can run; history reads/replay retry
		// settlement and report the journal failure until it is repaired.
		s.actionMutationLog(slog.LevelWarn, "job action journal commit incomplete", "module", "jobs", "receipt", true, "job_id", b.Record.JobID,
			"command_id", action.Receipt.CommandID, "cause", err.Error(), "effect", "admission saved; action history requires recovery")
	}
	return nil
}
