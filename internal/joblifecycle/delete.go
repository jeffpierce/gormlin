package joblifecycle

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

// Delete removes a job and its log, active or archived.
func (s *Service) Delete(id, by string) error { return s.DeleteContext(context.Background(), id, by) }

func (s *Service) DeleteContext(ctx context.Context, id, by string) error {
	return s.deleteContext(ctx, id, by, nil)
}

// DeleteArchived is the delete the storage sweep uses. It removes a job only if the job is in the
// archive right now and was archived before archivedBefore; a job that is active (it was restored), or
// was archived again later, or has no recorded archive time, is refused with an error that satisfies
// errors.Is for jobfiles.ErrNotArchived, ErrArchivedTooRecently or ErrArchiveAgeUnknown, and nothing is
// removed. The placement is read and the removal committed under the same locks that place the job, so
// there is no gap in which a restore can be missed. Every guard of the kind still runs, in unattended
// mode (jobfiles.UnattendedDelete): a result that was not delivered refuses the delete.
func (s *Service) DeleteArchived(ctx context.Context, id, by string, archivedBefore time.Time) error {
	if ctx == nil {
		return fmt.Errorf("job deletion requires a context")
	}
	return s.deleteContext(jobfiles.WithUnattendedDelete(ctx), id, by, &archivedBefore)
}

func (s *Service) archiveGateRefusal(ctx context.Context, id string, inArchive bool, before time.Time) error {
	if !inArchive {
		return fmt.Errorf("job %s: %w", id, jobfiles.ErrNotArchived)
	}
	at, err := s.jobs.ArchivedAt(ctx, id)
	switch {
	case err != nil:
		return fmt.Errorf("job %s: %w", id, err)
	case !at.Before(before):
		return fmt.Errorf("job %s: %w (archived %s)", id, jobfiles.ErrArchivedTooRecently, at.Format(time.RFC3339))
	}
	return nil
}

func (s *Service) deleteContext(ctx context.Context, id, by string, archivedBefore *time.Time) error {
	if ctx == nil {
		return fmt.Errorf("job deletion requires a context")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	ownerAction := "delete\x00" + by
	s.mu.Lock()
	var notifyDeleted func()
	var notifyFiles func()
	var notifyOwner func()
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
		if notice != nil && (settled || (!attempted && !noticeExisting)) {
			if s.pendingDeleteNotices[id] == notice {
				delete(s.pendingDeleteNotices, id)
			}
			releaseNotice = true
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
		if notifyDeleted != nil {
			defer notifyDeleted()
		}
		if notifyOwner != nil {
			defer notifyOwner()
		}
		if notifyFiles != nil {
			defer notifyFiles()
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
	if err := ctx.Err(); err != nil {
		return err
	}
	job, pending := s.pendingDeletes[id]
	if !pending {
		var err error
		var inArchive bool
		job, inArchive, err = s.find(id)
		if err == nil && archivedBefore != nil {
			// An early refusal that skips the guards of a job that is not due; CommitArchived decides again under the placement lock.
			if refusal := s.archiveGateRefusal(ctx, id, inArchive, *archivedBefore); refusal != nil {
				return fail("delete", id, by, refusal)
			}
		}
		if err != nil {
			if !jobfiles.IsMissing(err) {
				return fail("delete", id, by, err)
			}
			// The envelope is already gone: an earlier delete got that far. Remove whatever it left beside it.
			left := s.pendingDeleteNotices[id]
			s.logLater("job delete repeated: envelope already removed; removing leftover sidecars", "module", "jobs", "job_id", id, "by", by, "owner_drop_owed", left != nil)
			if err := s.jobs.DeleteOrphanSidecarsDeferred(id, by, &notifyFiles); err != nil {
				return fail("delete_orphan_sidecars", id, by, err)
			}
			if left == nil {
				return nil
			}
			// The earlier attempt reserved the owner's scope and never finished telling the owner. Finish it from the
			// job it deleted.
			job, pending = left.job, true
		}
	}
	ownerUse, err := s.enterOwnedKindLocked(job.Kind, id, ownerAction)
	if err != nil {
		return fail("delete", id, by, err)
	}
	sy, err := s.syncer(job)
	if err != nil {
		return fail("delete", id, by, err)
	}
	if !pending {
		if job.State == jobfiles.StateRunning || job.State == jobfiles.StateHeld {
			return fail("delete", id, by, fmt.Errorf("job %s is still %s; stop it before it can be deleted", id, job.State))
		}
		guards := s.deleteGuards[job.Kind]
		if len(guards) == 0 {
			return fail("delete", id, by, fmt.Errorf("cannot verify retained results for %s job %s; its owner is unavailable", job.Kind, id))
		}
		verification, err := s.jobs.BeginDeleteVerification(id)
		if err != nil {
			return fail("delete", id, by, err)
		}
		defer verification.Cancel()
		var verificationErr error
		for _, guard := range guards {
			if ownerUse != nil {
				verificationErr = errors.Join(verificationErr, s.callOwnedError(func() error { return guard(ctx, job) }))
			} else {
				verificationErr = errors.Join(verificationErr, guard(ctx, job))
			}
		}
		if verificationErr != nil {
			return fail("delete", id, by, fmt.Errorf("cannot delete job %s until its owed result is preserved or transferred; keep or archive it while ownership is unverified: %w", id, verificationErr))
		}
		var releaseFence func()
		if fence := s.deleteFences[job.Kind]; fence != nil {
			releaseFence, err = fence(ctx, job)
			if err != nil {
				if releaseFence != nil {
					releaseFence()
				}
				return fail("delete", id, by, fmt.Errorf("cannot protect the retained result for job %s; keep or archive it: %w", id, err))
			}
		}
		defer func() {
			if releaseFence != nil {
				releaseFence()
			}
		}()
		if err = ctx.Err(); err != nil {
			return fail("delete", id, by, err)
		}
		notice, noticeExisting, err = s.reserveLifecycleNotification(sy, job, s.pendingDeleteNotices)
		if err != nil {
			return fail("delete", id, by, err)
		}
		if err = ctx.Err(); err != nil {
			return fail("delete", id, by, err)
		}
		attempted = true
		if archivedBefore != nil {
			notifyFiles, err = verification.CommitArchived(job, by, *archivedBefore)
		} else {
			notifyFiles, err = verification.Commit(job, by)
		}
		if releaseFence != nil {
			releaseFence()
			releaseFence = nil
		}
		if err != nil {
			// A nil file notification is the delete owner's explicit proof
			// that this attempt never entered physical mutation. An older
			// unresolved reservation still stays held for its own retry.
			if notifyFiles == nil && !noticeExisting {
				attempted = false
			}
			return fail("delete", id, by, err)
		}
		s.pendingDeletes[id] = job
	}
	if pending {
		s.logLater("job delete repeated: files already removed; finishing the owner drop", "module", "jobs", "job_id", id, "kind", job.Kind, "by", by)
		notice, noticeExisting, err = s.reserveLifecycleNotification(sy, job, s.pendingDeleteNotices)
		if err != nil {
			return fail("delete", id, by, err)
		}
	}
	attempted = true
	if observer, ok := sy.(DeletedSnapshotObserver); ok {
		notifyDeleted = func() { observer.JobDeleted(job) }
	}
	if drop, ok := sy.(deferredDropSyncer); ok {
		if ownerUse != nil {
			notifyOwner, err = s.callOwned(func() (func(), error) { return drop.JobDroppedDeferred(id, true) })
		} else {
			notifyOwner, err = drop.JobDroppedDeferred(id, true)
		}
	} else {
		err = sy.JobDropped(id, true)
	}
	if err != nil {
		return fail("delete", id, by, fmt.Errorf("files deleted but the %s owner could not drop its copy; delete again to finish: %w", job.Kind, err))
	}
	delete(s.pendingDeletes, id)
	settled = true
	diagnostic = func() { s.done("delete", job, by) }
	return nil
}
