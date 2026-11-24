package jobs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type actionLookupMode uint8

const (
	activeAction actionLookupMode = iota
	retainedAction
	foregroundAction
)

// lockActionLookup returns with s.mu held on every return, including errors.
// Its caller holds the per-job mutation admission and must unlockMutation.
// A missing lookup index
// is not proof of a new command: an older index might have been lost while
// its authoritative journal remains. Scan a fixed snapshot outside the job
// mutex, then recheck under the lock before repairing or admitting anything.
func (s *Store) lockActionLookup(ctx context.Context, target seam.JobTarget, command seam.OpaqueID, mode actionLookupMode) (body, seam.JobAction, bool, bool, error) {
	locked := false
	var detached []func()
	defer func() {
		if p := recover(); p != nil {
			if !locked {
				s.mu.Lock()
				s.notifications = append(detached, s.notifications...)
			}
			panic(p)
		}
	}()
	load := func() (body, error) {
		if mode != activeAction {
			return s.loadRetained(target)
		}
		return s.load(target)
	}
	s.mu.Lock()
	locked = true
restart:
	b, err := load()
	if err != nil {
		return body{}, seam.JobAction{}, false, false, err
	}
	if mode == foregroundAction && b.archivedHome {
		if b.Record.State != seam.JobTerminal {
			return body{}, seam.JobAction{}, false, false, jobErr(seam.CodeJobConflict, "archived foreground job is not terminal")
		}
		return b, seam.JobAction{}, false, false, nil
	}
	action, exists, committed, err := s.journalAction(b, command)
	var damagedIndex *actionIndexReadError
	if err != nil && !errors.As(err, &damagedIndex) {
		return body{}, seam.JobAction{}, false, false, err
	}
	if exists {
		return b, action, exists, committed, nil
	}
	history, size, err := s.actionSnapshotRef(target, b.ActionAnchor != nil)
	detached = s.notifications
	s.notifications = nil
	s.mu.Unlock()
	locked = false
	// Keep this operation's callbacks private while another job uses s.mu.
	lockAgain := func() {
		s.mu.Lock()
		locked = true
		s.notifications = append(detached, s.notifications...)
		detached = nil
	}
	if err != nil {
		lockAgain()
		return body{}, seam.JobAction{}, false, false, storeErr("read action history", err)
	}
	var prior actionJournalRecord
	var found, priorCommitted bool
	// A recovered active segment can contain progress for an admission whose
	// preparation remains in a retained predecessor. Do not treat the progress
	// itself as an admission; resolve its exact receipt after this bounded scan.
	var firstRetainedProgress, lastRetainedProgress *actionJournalRecord
	err = scanActionReader(&actionSnapshot{store: s, target: target, history: history, size: size}, target, func(_ int64, row actionJournalRecord) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if row.Action.Receipt.CommandID != command {
			return nil
		}
		switch row.Phase {
		case "prepared":
			if firstRetainedProgress != nil {
				return fmt.Errorf("action preparation follows retained progress")
			}
			if priorCommitted {
				return fmt.Errorf("action command has multiple committed admissions")
			}
			prior, found, priorCommitted = row, true, false
		case "committed":
			if !found || prior.Phase != "prepared" || !reflect.DeepEqual(prior.Action, row.Action) {
				return fmt.Errorf("action settlement has no matching preparation")
			}
			prior, priorCommitted = row, true
		case "aborted":
			if !found || prior.Phase != "prepared" || !reflect.DeepEqual(prior.Action, row.Action) {
				return fmt.Errorf("action abort has no matching preparation")
			}
			prior, priorCommitted = row, false
		case "progress":
			if !priorCommitted && !found {
				if firstRetainedProgress == nil {
					copy := row
					firstRetainedProgress, lastRetainedProgress = &copy, &copy
					return nil
				}
				if !sameRetainedProgress(lastRetainedProgress.Action, row.Action) {
					return fmt.Errorf("retained action progress conflicts")
				}
				copy := row
				lastRetainedProgress = &copy
				return nil
			}
			if !priorCommitted || !sameRetainedProgress(prior.Action, row.Action) {
				return fmt.Errorf("action progress has no committed admission")
			}
			prior = row
		}
		return nil
	})
	if err != nil {
		lockAgain()
		return body{}, seam.JobAction{}, false, false, storeErr("read action history", err)
	}
	if !found {
		// A previous segment can be retained but temporarily unreadable after
		// recovery. Once available, recover a known exact receipt from its
		// proven prefix rather than treating the current segment as complete.
		prior, found, err = s.findRetainedAction(ctx, target, command)
		if err != nil {
			lockAgain()
			return body{}, seam.JobAction{}, false, false, storeErr("read retained action history", err)
		}
		priorCommitted = found
	}
	if firstRetainedProgress != nil {
		if !priorCommitted || !sameRetainedProgress(prior.Action, firstRetainedProgress.Action) {
			lockAgain()
			return body{}, seam.JobAction{}, false, false, storeErr("read retained action history", fmt.Errorf("action progress has no matching retained admission"))
		}
		// Retain the old admission's uncertainty when its progress is projected
		// from the newer segment; the immutable receipt itself is unchanged.
		observation := prior.Action.ReplayIdentityObservation
		prior = *lastRetainedProgress
		if prior.Action.ReplayIdentityObservation == "" {
			prior.Action.ReplayIdentityObservation = observation
		}
	}
	lockAgain()
	b, err = load()
	if err != nil {
		return body{}, seam.JobAction{}, false, false, err
	}
	action, exists, committed, err = s.journalAction(b, command)
	damagedIndex = nil
	if err != nil && !errors.As(err, &damagedIndex) {
		return body{}, seam.JobAction{}, false, false, err
	}
	if exists {
		return b, action, exists, committed, nil
	}
	currentHistory, _, err := s.actionSnapshotRef(target, b.ActionAnchor != nil)
	if err != nil {
		return body{}, seam.JobAction{}, false, false, storeErr("read action history", err)
	}
	if currentHistory != history {
		goto restart
	}
	if found {
		if err = s.withActions(target, func(dir string) error {
			if damagedIndex != nil {
				if repairErr := repairActionIndex(dir, prior, damagedIndex); repairErr != nil {
					if !priorCommitted {
						return fmt.Errorf("uncommitted action identity cannot use recovered progress: %w", repairErr)
					}
					if _, statErr := os.Stat(actionRecoveredIndexPath(dir, command)); !errors.Is(statErr, os.ErrNotExist) {
						return fmt.Errorf("recovered action index cannot be replaced safely: %w", repairErr)
					}
					prior.Action.ProgressObservation = seam.JobProgressPriorUnknown
					prior.Phase = "progress"
					if appendErr := appendActionRecord(dir, prior); appendErr != nil {
						return fmt.Errorf("write recovered progress: %w", appendErr)
					}
					if alternateErr := writeActionIndexAt(actionRecoveredIndexPath(dir, command), prior); alternateErr != nil {
						return fmt.Errorf("preserve damaged index: %v; write recovered index: %w", repairErr, alternateErr)
					}
					cause := repairErr.Error()
					s.afterMutation(func() {
						s.log.Warn("job action index recovered separately", "job_id", target.JobID, "command_id", command, "cause", cause, "effect", "damaged index retained; earlier progress remains unknown")
					})
				}
				return nil
			}
			return writeActionIndex(dir, prior)
		}); err != nil {
			return body{}, seam.JobAction{}, false, false, storeErr("repair action index", err)
		}
		s.afterMutation(func() {
			s.log.Warn("job action lookup recovered", "module", "jobs", "receipt", true, "job_id", target.JobID, "command_id", command,
				"effect", "retained journal evidence restored the exact command identity")
		})
		return b, prior.Action, true, priorCommitted, nil
	}
	if damagedIndex != nil {
		return body{}, seam.JobAction{}, false, false, storeErr("resolve damaged action index", damagedIndex)
	}
	return b, seam.JobAction{}, false, false, nil
}

// Progress may update a replay observation on a final action, but cannot
// change its immutable receipt, terminal state, or terminal reason.
func sameRetainedProgress(previous, next seam.JobAction) bool {
	if !reflect.DeepEqual(previous.Receipt, next.Receipt) || !validActionState(next.State) || !actionTransition(previous.State, next.State) {
		return false
	}
	return !actionFinal(previous.State) || (previous.State == next.State && previous.ReasonCode == next.ReasonCode)
}
