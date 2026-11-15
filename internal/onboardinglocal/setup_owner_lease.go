package onboardinglocal

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

// setupOwnerLease keeps a separate release reservation from the admission pin:
// the pin may be released while this lease still protects live setup cleanup.
type setupOwnerLease struct {
	ticket      *setupReleaseTicket
	reservation *jobfiles.FinalizationRelease
	lease       *jobfiles.OwnerOperationLease
	bound       bool
	handedOff   bool
	// releasing is guarded by Manager.mu when the owner belongs to an op.
	releasing bool
}

var errSetupShutdownHandoff = errors.New("setup authority is transferring during shutdown")

// The caller publishes the pre-reserved owner before acquisition so shutdown
// can request transfer even while the worker is entering Jobs.
func acquireSetupOwnerLease(ctx context.Context, store *jobfiles.Store, id string, o *setupOwnerLease) error {
	if store == nil || ctx == nil || id == "" || o == nil || o.reservation == nil {
		return errors.New("setup owner authority is unavailable")
	}
	lease, transferred, err := o.reservation.TryAcquireOwner(ctx, id)
	if err != nil {
		return err
	}
	if transferred {
		o.handedOff = true
		return errSetupShutdownHandoff
	}
	o.lease, o.bound = lease, true
	return nil
}

func (o *setupOwnerLease) bind() (bool, error) {
	if o == nil || o.reservation == nil {
		return false, errors.New("setup owner release reservation is unavailable")
	}
	if o.lease == nil || o.bound {
		return o.handedOff, nil
	}
	transferred, err := o.reservation.BindOwnerOrTransfer(o.lease)
	if err != nil {
		return false, err
	}
	o.bound = true
	o.handedOff = transferred
	return transferred, nil
}

// True means Jobs has accepted release ownership even when immediate release
// is busy. False leaves the exact reservation and lease with the caller.
func (o *setupOwnerLease) transferRelease() (bool, error) {
	if o == nil || o.reservation == nil {
		return false, errors.New("setup owner release reservation is unavailable")
	}
	if !o.handedOff {
		if _, err := o.bind(); err != nil {
			return false, err
		}
		if !o.handedOff {
			if err := o.reservation.FinishHandoff(); err != nil {
				return false, err
			}
			if err := o.reservation.Transfer(); err != nil {
				return false, err
			}
			o.handedOff = true
		}
	}
	return true, o.reservation.TryRelease()
}
