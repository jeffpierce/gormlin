package dag

import (
	"context"
	"encoding/base64"
	"sort"
	"strings"
	"time"
)

// ClaimPendingCancelActions pages independently of the DAG catalog. The
// cursor advances across active and unresolved rows, so a held action cannot
// hide later rows. Completed tombstones remain available to exact lookup but
// are not pending work. Claims are exclusive and must be released on every exit.
func (s *Store) ClaimPendingCancelActions(ctx context.Context, after string, limit int) ([]*CancelAction, string, error) {
	if ctx == nil || s == nil || s.homes == nil || s.homes.Jobs == nil || limit <= 0 || limit > maxCancelActionPage {
		return nil, "", invalid("cancel_action_page", "The cancellation page is invalid.")
	}
	root, err := s.homes.Jobs.TryAuthorityID(ctx)
	if err != nil {
		return nil, "", err
	}
	last := ""
	if after != "" {
		decoded, err := base64.RawURLEncoding.DecodeString(after)
		if err != nil {
			return nil, "", invalid("cancel_action_cursor", "The cancellation cursor is invalid.")
		}
		parts := strings.Split(string(decoded), "\x00")
		if len(parts) != 3 || parts[0] != root || !cancelActionID(parts[1]) || !cancelActionID(parts[2]) {
			return nil, "", invalid("cancel_action_cursor", "The cancellation cursor is invalid.")
		}
		last = parts[1] + "\x00" + parts[2]
	}
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	if !cancelActions.TryLock() {
		return nil, "", cancelActionBusy()
	}
	defer cancelActions.Unlock()
	keys := make([]string, 0)
	for k, r := range cancelActions.items {
		if k.root == root && r.phase != CancelActionRecordReturned {
			value := k.run + "\x00" + k.command
			if value > last {
				keys = append(keys, value)
			}
		}
	}
	sort.Strings(keys)
	claims := make([]*CancelAction, 0, limit)
	next := ""
	for i, value := range keys {
		parts := strings.SplitN(value, "\x00", 2)
		r := cancelActions.items[cancelActionKey{root, parts[0], parts[1]}]
		if r != nil && !r.active && !r.closing {
			r.active = true
			claims = append(claims, &CancelAction{record: r})
		}
		if len(claims) == limit && i+1 < len(keys) {
			next = base64.RawURLEncoding.EncodeToString([]byte(root + "\x00" + value))
			break
		}
	}
	return claims, next, nil
}

// ReleaseClaim only transfers exclusive access. Entered phases stay retained.
// It is safe to defer during panic unwinding and invokes no external code.
func (a *CancelAction) ReleaseClaim() error {
	cancelActions.Lock()
	defer cancelActions.Unlock()
	if a == nil || a.released {
		return nil
	}
	r, err := a.locked()
	if err != nil {
		return err
	}
	r.active = false
	a.released = true
	return nil
}

// OwnedBy validates the exact originating Service token, not merely a shared
// Jobs root. It is a point-in-time check; Begin rechecks a closed token.
func (a *CancelAction) OwnedBy(owner *CancelActionProducerOwner) (bool, error) {
	cancelActions.Lock()
	defer cancelActions.Unlock()
	r, err := a.locked()
	if err != nil {
		return false, err
	}
	return r.producerBound && owner != nil && r.producerOwner == owner && !owner.closed.Load(), nil
}

func (a *CancelAction) FinishNoEffect() error {
	cancelActions.Lock()
	r, err := a.locked()
	if err != nil {
		cancelActions.Unlock()
		return err
	}
	if r.phase != CancelActionReady {
		cancelActions.Unlock()
		return cancelActionBusy()
	}
	r.active = false
	r.closing = true
	a.released = true
	slot := r.slot
	cancelActions.Unlock()
	disposeCancelActionSlot(slot)
	return nil
}

// Complete releases only the claim; the confirmed tombstone and its root
// remain until peer projections have an authoritative invalidation protocol.
func (a *CancelAction) Complete() error {
	cancelActions.Lock()
	defer cancelActions.Unlock()
	r, err := a.locked()
	if err != nil {
		return err
	}
	if r.phase != CancelActionRecordReturned {
		return cancelActionBusy()
	}
	r.active = false
	a.released = true
	return nil
}

// ReportUnconfirmed admits one bounded diagnostic per entered phase. It does
// not resolve, retry, or clear the underlying effect.
func (a *CancelAction) ReportUnconfirmed(phase CancelActionPhase) (bool, error) {
	var bit uint8
	switch phase {
	case CancelActionStopEntered:
		bit = 1
	case CancelActionMessageEntered:
		bit = 2
	case CancelActionCaptureEntered:
		bit = 4
	case CancelActionRecordEntered:
		bit = 8
	case CancelActionReady:
		bit = 16
	case CancelActionStopReturned:
		bit = 32
	case CancelActionMessageReturned:
		bit = 64
	case CancelActionCaptureReturned:
		bit = 128
	default:
		return false, invalid("cancel_action_phase", "The cancellation phase is not unconfirmed.")
	}
	cancelActions.Lock()
	defer cancelActions.Unlock()
	r, err := a.locked()
	if err != nil {
		return false, err
	}
	if r.phase != phase {
		return false, cancelActionBusy()
	}
	if bit >= 16 && !r.producerBound {
		return false, cancelActionBusy()
	}
	if r.reported&bit != 0 {
		return false, nil
	}
	r.reported |= bit
	return true, nil
}

// A pre-reserved slot owns every retained root until TryClose succeeds. No
// root call occurs under the registry mutex; failure or panic keeps the slot.
func drainCancelActionCleanup() {
	for range cancelActions.wake {
		for {
			cancelActions.Lock()
			for _, r := range cancelActions.items {
				if r.producerOwner != nil && r.producerOwner.closed.Load() {
					r.producer = nil
				}
			}
			var pending []*cancelActionSlot
			for slot := range cancelActions.slots {
				if slot.cleanup.Load() {
					pending = append(pending, slot)
				}
			}
			cancelActions.Unlock()
			if len(pending) == 0 {
				break
			}
			for _, slot := range pending {
				closed := false
				func() {
					defer func() { _ = recover() }()
					root := slot.root.Load()
					closed = root == nil || root.TryClose() == nil
				}()
				if !closed {
					continue
				}
				cancelActions.Lock()
				for key, r := range cancelActions.items {
					if r.slot == slot && r.closing {
						delete(cancelActions.items, key)
					}
				}
				delete(cancelActions.slots, slot)
				cancelActions.Unlock()
			}
			select {
			case <-cancelActions.wake:
			case <-time.After(10 * time.Millisecond):
			}
		}
	}
}
