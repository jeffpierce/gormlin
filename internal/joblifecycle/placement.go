package joblifecycle

import (
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

// A deferred drop makes it safe to hold a placement lease through the owner
// projection change without running observers under lifecycle ownership.
type deferredDropSyncer interface {
	JobDroppedDeferred(string, bool) (func(), error)
}

type deferredRestoreSyncer interface {
	JobRestoredDeferred(jobfiles.Job) (func(), error)
}

func restoreJob(sy Syncer, job jobfiles.Job) (func(), error) {
	if restore, ok := sy.(deferredRestoreSyncer); ok {
		return restore.JobRestoredDeferred(job)
	}
	return nil, sy.JobRestored(job)
}

// place moves one job into (archive) or out of the archive. requireArchived refuses, under the same lock that
// places the job, a job that is not in the archive right now (jobfiles.ErrNotArchived): it is how FinishArchive
// avoids moving something a person restored. still, when set, is the caller's own eligibility rule for a job in the
// active folder: it is called with the envelope as it is under the placement lock, just before the move, and a
// job it refuses is not moved (ErrNoLongerEligible). It must only read; it runs while the lifecycle lock is held.
func (s *Service) place(id, by string, archive, requireArchived bool, still func(jobfiles.Job) error) error {
	action := "unarchive"
	if archive {
		action = "archive"
	}
	ownerAction := action + "\x00" + by
	s.mu.Lock()
	var lease *jobfiles.PlacementLease
	var notifications []func()
	var diagnostic func()
	var notice *lifecycleNotification
	var ownerUse *KindRegistration
	var noticeExisting, attempted, settled bool
	fail := func(action, id, by string, err error) error {
		diagnostic = func() { s.fail(action, id, by, err) }
		return err
	}
	defer func() {
		prior := recover()
		if prior != nil {
			defer func() { panic(prior) }()
		}
		releaseNotice := false
		if notice != nil {
			if settled || (!attempted && !noticeExisting) {
				if s.pendingPlacementNotices[id] == notice {
					delete(s.pendingPlacementNotices, id)
				}
				releaseNotice = true
			}
		}
		if lease != nil {
			lease.Release()
		}
		if ownerUse != nil {
			if prior != nil || (attempted && !settled) {
				ownerUse.pending[id] = ownerAction
			} else if settled {
				delete(ownerUse.pending, id)
			}
		}
		s.unlockAndLog()
		if ownerUse != nil {
			defer func() {
				value := recover()
				ownerUse.completeUse(id, ownerAction, value != nil)
				if value != nil {
					panic(value)
				}
			}()
		}
		if diagnostic != nil {
			defer diagnostic()
		}
		for i := len(notifications) - 1; i >= 0; i-- {
			defer notifications[i]()
		}
		if notice != nil {
			if releaseNotice && notice.release != nil {
				defer notice.release()
			}
			if attempted && notice.mark != nil {
				notice.mark()
			}
		}
	}()
	job, inArchive, err := s.find(id)
	if err != nil {
		return fail(action, id, by, err)
	}
	if requireArchived && !inArchive {
		return jobfiles.ErrNotArchived
	}
	if still != nil {
		if err := stillEligible(id, job, inArchive, still); err != nil {
			return fail(action, id, by, err)
		}
	}
	if inArchive == archive {
		// An earlier attempt moved the envelope and stopped. Moving is idempotent: what is left moves now and the
		// owner is told, so a repeat finishes the work instead of refusing.
		s.logLater("job placement repeated: envelope already in the target folder; finishing what is left", "module", "jobs", "job_id", id, "kind", job.Kind, "action", action, "by", by)
	}
	ownerUse, err = s.enterOwnedKindLocked(job.Kind, id, ownerAction)
	if err != nil {
		return fail(action, id, by, err)
	}
	sy, err := s.syncer(job)
	if err != nil {
		return fail(action, id, by, err)
	}
	drop, deferred := sy.(deferredDropSyncer)
	if _, needsReservation := sy.(lifecycleNotificationOwner); needsReservation && !deferred {
		return fail(action, id, by, fmt.Errorf("job %s owner cannot protect lifecycle notification during placement", id))
	}
	if deferred {
		lease, err = s.jobs.BeginPlacement(id)
		if err != nil {
			return fail(action, id, by, err)
		}
		// The file may have changed before the lease was acquired.
		current, _, readErr := s.find(id)
		if readErr != nil || current.Kind != job.Kind {
			if readErr == nil {
				readErr = fmt.Errorf("job %s changed owner during placement; retry", id)
			}
			return fail(action, id, by, readErr)
		}
		job = current
		if still != nil {
			// The lease is held now: nothing can write, archive or restore this job until it is released.
			if err := stillEligible(id, job, false, still); err != nil {
				return fail(action, id, by, err)
			}
		}
		notice, noticeExisting, err = s.reserveLifecycleNotification(sy, job, s.pendingPlacementNotices)
		if err != nil {
			return fail(action, id, by, err)
		}
		attempted = true
		var notify func()
		notify, err = lease.Move(archive)
		if notify != nil {
			notifications = append(notifications, notify)
		}
	} else if archive {
		err = s.jobs.Archive(id)
	} else {
		err = s.jobs.Unarchive(id)
	}
	if err != nil {
		if !deferred {
			notify, reconcileErr := s.reconcilePlacement(id, sy)
			if notify != nil {
				notifications = append(notifications, notify)
			}
			return fail(action, id, by, errors.Join(err, reconcileErr))
		}
		var notify func()
		var reconcileErr error
		if ownerUse != nil {
			notify, reconcileErr = s.callOwned(func() (func(), error) { return s.reconcileDeferredPlacement(id, sy, drop) })
		} else {
			notify, reconcileErr = s.reconcileDeferredPlacement(id, sy, drop)
		}
		if notify != nil {
			notifications = append(notifications, notify)
		}
		if reconcileErr == nil {
			settled = true
		}
		return fail(action, id, by, errors.Join(err, reconcileErr))
	}
	if archive {
		if deferred {
			var notify func()
			if ownerUse != nil {
				notify, err = s.callOwned(func() (func(), error) { return drop.JobDroppedDeferred(id, false) })
			} else {
				notify, err = drop.JobDroppedDeferred(id, false)
			}
			if notify != nil {
				notifications = append(notifications, notify)
			}
		} else {
			err = sy.JobDropped(id, false)
		}
		if err != nil {
			return fail(action, id, by, fmt.Errorf("job archived but the %s owner could not drop its copy; archive again to finish: %w", job.Kind, err))
		}
	} else {
		job, _, err = s.find(id)
		if err == nil {
			var notify func()
			if ownerUse != nil {
				notify, err = s.callOwned(func() (func(), error) { return restoreJob(sy, job) })
			} else {
				notify, err = restoreJob(sy, job)
			}
			if notify != nil {
				notifications = append(notifications, notify)
			}
		}
		if err != nil {
			return fail(action, id, by, fmt.Errorf("job %s is back in the active folder but its %s owner could not load it: %w", id, job.Kind, err))
		}
	}
	settled = true
	diagnostic = func() { s.done(action, job, by) }
	return nil
}

func (s *Service) reconcileDeferredPlacement(id string, sy Syncer, drop deferredDropSyncer) (func(), error) {
	job, archived, err := s.find(id)
	if err != nil {
		return nil, err
	}
	if archived {
		return drop.JobDroppedDeferred(id, false)
	}
	return restoreJob(sy, job)
}

// ErrNoLongerEligible is why ArchiveIf did not move a job: it is not in the active folder, or the caller's rule
// refuses it as it is now (a person restored it, or something wrote it, after the caller looked).
var ErrNoLongerEligible = errors.New("the job is no longer eligible to be archived")

func stillEligible(id string, job jobfiles.Job, inArchive bool, still func(jobfiles.Job) error) error {
	if inArchive {
		return fmt.Errorf("job %s: %w: it is already in the archive", id, ErrNoLongerEligible)
	}
	if err := still(job); err != nil {
		return fmt.Errorf("job %s: %w: %v", id, ErrNoLongerEligible, err)
	}
	return nil
}
