package onboardinglocal

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

// setupPinnedAttempt is evidence of one exact write, not a setup owner lease.
// Its semantic owner must retain both its lease and this attempt until resolved.
type setupPinnedAttempt struct {
	store     *jobfiles.Store
	pin       *jobfiles.FinalizationPin
	release   *jobfiles.FinalizationRelease
	bound     bool
	handedOff bool
	// admissionResolved is guarded by Manager.mu. It keeps a completed
	// reconciliation resumable if release transfer encounters contention.
	admissionResolved bool
	prepared          jobfiles.Job
	notify            func()
	notified          sync.Once
}

// beginSetupAdmissionPinnedAttempt acquires and binds atomically. On a
// shutdown transfer, Jobs owns release and the caller must not use the pin.
// The reserved Jobs slot must have been published before this call.
func beginSetupAdmissionPinnedAttempt(ctx context.Context, store *jobfiles.Store, jobID string, release *jobfiles.FinalizationRelease) (*setupPinnedAttempt, error) {
	if store == nil || release == nil || jobID == "" {
		return nil, errors.New("setup write authority is unavailable")
	}
	pin, transferred, err := release.TryAcquirePin(ctx, jobID)
	if err != nil {
		return nil, err
	}
	if transferred {
		return nil, errSetupShutdownHandoff
	}
	return &setupPinnedAttempt{store: store, pin: pin, release: release, bound: true}, nil
}

func (a *setupPinnedAttempt) bindRelease() (bool, error) {
	if a.release == nil || a.bound {
		return a.handedOff, nil
	}
	transferred, err := a.release.BindOrTransfer(a.pin)
	if err != nil {
		return false, err
	}
	a.bound = true
	a.handedOff = transferred
	return transferred, nil
}

// transferRelease is called only when the owner has finished using the pin.
// True transfers responsibility to Jobs even if immediate release is busy.
// False requires the caller to keep this exact attempt and retry.
func (a *setupPinnedAttempt) transferRelease() (bool, error) {
	if a == nil || a.pin == nil {
		return true, nil
	}
	if a.release == nil {
		err := a.pin.TryClose()
		return err == nil, err
	}
	if !a.handedOff {
		if _, err := a.bindRelease(); err != nil {
			return false, err
		}
		if !a.handedOff {
			if err := a.release.FinishHandoff(); err != nil {
				return false, err
			}
			if err := a.release.Transfer(); err != nil {
				return false, err
			}
			a.handedOff = true
		}
	}
	return true, a.release.TryRelease()
}

func beginSetupPinnedAttempt(store *jobfiles.Store, jobID string) (*setupPinnedAttempt, error) {
	if store == nil || jobID == "" {
		return nil, errors.New("setup write authority is unavailable")
	}
	pin, err := store.BeginFinalization(jobID)
	if err != nil {
		return nil, err
	}
	return &setupPinnedAttempt{store: store, pin: pin}, nil
}

func (a *setupPinnedAttempt) setPrepared(prepared jobfiles.Job) error {
	if a == nil || a.pin == nil || prepared.ID == "" || a.prepared.ID != "" {
		return errors.New("setup write candidate is unavailable")
	}
	prepared.Body = append([]byte(nil), prepared.Body...)
	a.prepared = prepared
	return nil
}

// write catches a writer panic after the notification slot was published.
// A nonnil slot proves only that I/O was attempted, never its outcome.
func (a *setupPinnedAttempt) write(ctx context.Context, expected jobfiles.Job) (matched, attempted bool, err error) {
	defer func() {
		if recover() != nil {
			matched, attempted, err = false, a.notify != nil, errors.New("setup write outcome is unconfirmed")
		}
	}()
	return a.store.ReplaceActiveIfUnchangedPinned(ctx, expected, a.prepared, a.pin, &a.notify)
}

// setupCreateAttempts bounds how often a create starts over when another job's
// write moved the jobs stamp between taking it and creating the file.
const setupCreateAttempts = 50

// create uses the same original pin as the admission read and preserves the
// notification slot as evidence that writer I/O was entered, including panic.
func (a *setupPinnedAttempt) create(ctx context.Context, log *slog.Logger) (created, attempted bool, err error) {
	defer func() {
		if recover() != nil {
			created, attempted, err = false, a.notify != nil, errors.New("setup admission outcome is unconfirmed")
		}
	}()
	// The stamp only guards the create against a listing it was not made from;
	// the setup start makes no such listing, so it takes the current stamp and
	// starts over when an unrelated write moved it first.
	for try := 1; ; try++ {
		created, attempted, err = a.store.CreateIfAbsentAtStampPinned(ctx, a.store.RetainedStamp(), a.prepared, a.pin, &a.notify)
		if attempted || err == nil || try == setupCreateAttempts || (!errors.Is(err, jobfiles.ErrRetainedChanged) && !errors.Is(err, jobfiles.ErrFinalizationBusy)) {
			return created, attempted, err
		}
		if ctx.Err() != nil {
			return false, false, ctx.Err()
		}
		log.Info("onboarding setup create started over", "module", "onboarding.local", "job_id", a.prepared.ID, "attempt", try, "cause", err.Error())
		time.Sleep(2 * time.Millisecond)
	}
}

func (a *setupPinnedAttempt) notifyOnce() (err error) {
	defer func() {
		if recover() != nil {
			err = errors.New("setup change notification failed")
		}
	}()
	if a != nil && a.notify != nil {
		a.notified.Do(func() {
			if a.notify != nil {
				a.notify()
			}
		})
	}
	return nil
}

// confirm does I/O and must run without setup projection locks. A matching
// file is still not publishable until the caller acquires pin.TryCommit.
func (a *setupPinnedAttempt) confirm(ctx context.Context, store *jobfiles.Store) error {
	if a == nil || a.pin == nil || store == nil || !a.store.SameAuthority(store) {
		return errors.New("setup write authority changed")
	}
	confirmed, err := store.ConfirmActiveReplacement(ctx, a.prepared)
	if err != nil {
		return err
	}
	if !confirmed {
		return errors.New("setup write outcome is unconfirmed")
	}
	return nil
}

// close must be called only outside setup projection locks.
func (a *setupPinnedAttempt) close() {
	if a != nil && a.pin != nil {
		a.pin.Close()
	}
}
