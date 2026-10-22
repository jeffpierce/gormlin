package message

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// providerPaceWait is one wait decision: how long, behind how many waiters,
// and whether an observed provider cooldown (rather than ordinary spacing) is
// the binding constraint.
type providerPaceWait struct {
	depth      int
	remaining  time.Duration
	until      time.Time
	status     int
	cause      string
	source     string
	retryAfter *time.Duration
	cooldown   bool
}

func (p *providerPacer) wait(ctx context.Context, key providerRouteKey) (time.Duration, error) {
	waited, _, err := p.waitWithDepth(ctx, key, nil)
	return waited, err
}

// waitWithDepth blocks until the exact account/route may start its next
// provider request. onWait runs outside the pacer lock before every sleep;
// first is true only for the sleep that queued this caller, so a cooldown
// extended by a later 429 is reported again with its new schedule.
func (p *providerPacer) waitWithDepth(ctx context.Context, key providerRouteKey, onWait func(wait providerPaceWait, first bool)) (time.Duration, int, error) {
	if p == nil || key.accountID == "" || key.routeID == "" {
		return 0, 0, nil
	}
	started := time.Now()
	depth := 0
	queued := false
	defer func() {
		if queued {
			p.mu.Lock()
			p.accounts[key.accountID].waiters--
			p.mu.Unlock()
		}
	}()
	for {
		if err := ctx.Err(); err != nil {
			return time.Since(started), depth, err
		}
		p.mu.Lock()
		state := p.routes[key]
		account := p.accounts[key.accountID]
		if account == nil {
			account = &accountPaceState{}
			p.accounts[key.accountID] = account
		}
		now := time.Now()
		ready := state.nextSlot
		if account.nextSlot.After(ready) {
			ready = account.nextSlot
		}
		cooldown := false
		if state.blockedUntil.After(ready) {
			ready, cooldown = state.blockedUntil, true
		}
		if !ready.After(now) {
			state.nextSlot = now.Add(p.interval)
			account.nextSlot = state.nextSlot
			p.routes[key] = state
			p.mu.Unlock()
			return time.Since(started), depth, nil
		}
		first := false
		if !queued {
			account.waiters++
			depth = account.waiters
			queued, first = true, true
		}
		remaining := time.Until(ready)
		p.mu.Unlock()
		if onWait != nil {
			wait := providerPaceWait{depth: depth, remaining: remaining, until: ready, cooldown: cooldown}
			if cooldown {
				// The evidence that set this schedule, never a later observation.
				wait.status, wait.cause = state.blockedStatus, state.blockedCause
				wait.source, wait.retryAfter = state.delaySource, state.retryAfter
			}
			onWait(wait, first)
		}
		if remaining <= 0 {
			continue
		}
		timer := time.NewTimer(remaining)
		select {
		case <-timer.C:
		case <-ctx.Done():
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			return time.Since(started), depth, ctx.Err()
		}
	}
}

// recordWait publishes one operation's current wait for the active-work
// projection. It is replaced on every wait decision and removed when the wait
// ends, so a reader never sees a schedule the pacer no longer holds.
func (p *providerPacer) recordWait(operationID seam.OpaqueID, key providerRouteKey, since time.Time, wait providerPaceWait) {
	if p == nil || operationID == "" {
		return
	}
	row := seam.ProviderRouteWait{Reason: seam.ProviderWaitPace, AccountID: key.accountID, RouteInstanceID: key.routeID,
		WaitingSince: since.UTC(), Until: wait.until.UTC(), QueueDepth: wait.depth}
	if wait.cooldown {
		row.Reason, row.ProviderStatus, row.ProviderCause, row.DelaySource = seam.ProviderWaitCooldown, wait.status, wait.cause, wait.source
		if wait.retryAfter != nil {
			ms := wait.retryAfter.Milliseconds()
			row.RetryAfterMS = &ms
		}
	}
	p.mu.Lock()
	p.waiting[operationID] = row
	p.mu.Unlock()
}

func (p *providerPacer) clearWait(operationID seam.OpaqueID) {
	if p == nil {
		return
	}
	p.mu.Lock()
	delete(p.waiting, operationID)
	p.mu.Unlock()
}

// activeWait returns a copy of the operation's current wait, if any.
func (p *providerPacer) activeWait(operationID seam.OpaqueID) *seam.ProviderRouteWait {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	row, ok := p.waiting[operationID]
	if !ok {
		return nil
	}
	if row.RetryAfterMS != nil {
		ms := *row.RetryAfterMS
		row.RetryAfterMS = &ms
	}
	return &row
}
