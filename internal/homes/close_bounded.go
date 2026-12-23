package homes

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

type closeAttempt struct {
	done chan struct{}
	err  error
}

// CloseWithin joins at most one close worker for this Homes. A deadline never
// implies a blocked close stopped: profile release remains held until a later
// caller explicitly observes successful completion.
func (h *Homes) CloseWithin(ctx context.Context) error {
	if h == nil {
		return nil
	}
	if ctx == nil {
		return errors.New("homes close requires a context")
	}
	if err := ctx.Err(); err != nil {
		h.closeHeld.Store(true)
		return errors.Join(jobfiles.ErrStoreBusy, err)
	}
	for {
		h.closeMu.Lock() // only ever held for a few assignments
		attempt := h.closeAttempt
		if attempt == nil {
			attempt = &closeAttempt{done: make(chan struct{})}
			h.closeAttempt = attempt
			go h.closeUntil(ctx, attempt)
		}
		h.closeMu.Unlock()
		select {
		case <-ctx.Done():
			h.closeHeld.Store(true)
			// Background work still running is named here, because the close's
			// caller may end the process (and its log) before that work can.
			return errors.Join(jobfiles.ErrStoreBusy, ctx.Err(), h.backgroundStillRunning())
		case <-attempt.done:
			// A worker stops at the deadline of the call that started it. This
			// call still has time, so it starts a worker of its own.
			if errors.Is(attempt.err, jobfiles.ErrStoreBusy) && ctx.Err() == nil {
				continue
			}
			h.closeHeld.Store(attempt.err != nil)
			return attempt.err
		}
	}
}

func (h *Homes) closeUntil(ctx context.Context, attempt *closeAttempt) {
	var err error
	defer func() {
		if recover() != nil {
			err = errors.New("homes close panicked; ownership retained")
		}
		h.closeMu.Lock()
		attempt.err = err
		if h.closeAttempt == attempt {
			h.closeAttempt = nil
		}
		close(attempt.done)
		h.closeMu.Unlock()
	}()
	timer := time.NewTicker(25 * time.Millisecond)
	defer timer.Stop()
	for {
		if err = ctx.Err(); err != nil {
			err = errors.Join(jobfiles.ErrStoreBusy, err)
			return
		}
		err = h.Close()
		if !errors.Is(err, jobfiles.ErrStoreBusy) {
			return
		}
		select {
		case <-ctx.Done():
			err = errors.Join(jobfiles.ErrStoreBusy, ctx.Err())
			return
		case <-timer.C:
		}
	}
}

// HoldProfile keeps the profile with this process after a close that succeeded:
// something the close does not wait for can still write under the root.
func (h *Homes) HoldProfile() { h.closeHeld.Store(true) }

// ProfileReleaseAllowed requires explicit observation after any timed-out or
// failed close; a late worker completion alone does not release profile scope.
func (h *Homes) ProfileReleaseAllowed() bool {
	return h == nil || (!h.closeHeld.Load() && (h.Jobs == nil || h.Jobs.AuthorityID() == ""))
}
