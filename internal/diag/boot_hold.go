package diag

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
)

// Until the configuration authority opens, the floor is the launch level (WARN unless --log-level): the level
// chosen in Admin lives in the settings under the data root, read only after the homes open. Everything logged
// in between (homes.Open, with the one-time jobs layout migration and its receipt) was judged against WARN and
// dropped before reaching any sink. HoldBelowFloor keeps the records the floor refuses, up to a bound;
// ReleaseHeld judges them again at the level now configured and forwards those that pass to every sink, with
// their original time and AttrHeld=true, so a line written late is not read as out of order.

// DefaultBootHoldLimit bounds the records held between the log file opening and the configured level.
const DefaultBootHoldLimit = 4096

// AttrHeld marks a record written when the held records were released, not when it was logged.
const AttrHeld = "held_until_level_known"

// HeldRelease is what one release did with the held records.
type HeldRelease struct {
	Held, Written, BelowLevel, Overflow int
}

type heldRecord struct {
	h     *Handler
	ctx   context.Context
	r     slog.Record
	state filterState
}

type bootHold struct {
	armed    atomic.Bool
	mu       sync.Mutex
	limit    int
	records  []heldRecord
	overflow int
}

// keep holds a record the floor refused while the hold is armed. A record that lost the race with a release is
// judged at once against the level the release saw, as a held one would have been.
func (b *bootHold) keep(ctx context.Context, h *Handler, r slog.Record, state filterState) error {
	if b == nil || !b.armed.Load() || r.Level < slog.LevelDebug {
		return nil
	}
	b.mu.Lock()
	if !b.armed.Load() {
		b.mu.Unlock()
		if h.admit(state, r.Level) {
			return h.forward(ctx, r)
		}
		return nil
	}
	defer b.mu.Unlock()
	if len(b.records) >= b.limit {
		b.overflow++
		return nil
	}
	b.records = append(b.records, heldRecord{h: h, ctx: context.WithoutCancel(ctx), r: r.Clone(), state: state})
	return nil
}

// HoldBelowFloor starts holding the records below the floor (Debug and above), for this handler and every
// handler derived from it, until ReleaseHeld.
func (h *Handler) HoldBelowFloor(limit int) {
	if limit <= 0 {
		limit = DefaultBootHoldLimit
	}
	h.hold.mu.Lock()
	defer h.hold.mu.Unlock()
	h.hold.limit, h.hold.records, h.hold.overflow = limit, nil, 0
	h.hold.armed.Store(true)
}

// ReleaseHeld ends the hold. Each held record that passes the current level and debug selection (or every one,
// with all) is forwarded to the sinks; the rest are dropped as the floor would have dropped them. ok is false
// when nothing was held (not armed, or already released).
func (h *Handler) ReleaseHeld(all bool) (out HeldRelease, ok bool) {
	h.hold.mu.Lock()
	if !h.hold.armed.Load() {
		h.hold.mu.Unlock()
		return HeldRelease{}, false
	}
	h.hold.armed.Store(false)
	records, overflow := h.hold.records, h.hold.overflow
	h.hold.records, h.hold.overflow = nil, 0
	h.hold.mu.Unlock()
	out = HeldRelease{Held: len(records), Overflow: overflow}
	for _, held := range records {
		if !all && !held.h.admit(held.state, held.r.Level) {
			out.BelowLevel++
			continue
		}
		held.r.AddAttrs(slog.Bool(AttrHeld, true))
		_ = held.h.forward(held.ctx, held.r)
		out.Written++
	}
	return out, true
}
