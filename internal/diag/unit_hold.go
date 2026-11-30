package diag

import (
	"context"
	"log/slog"
)

// holdUnit holds a unit event routed to the boot hold. The route was decided
// before the event was built; if the hold released since, the event is
// judged now against the level the release left, as a held one would have
// been at release, and forwarded when it passes. A module-less event passes
// on the floor alone, the rule unitRouteFor gave it. The legacy keep drops a
// record that finds the hold already released, which for a unit event would
// lose an end the configured level admits.
func holdUnit(ctx context.Context, h *Handler, r slog.Record, state filterState) error {
	b := h.hold
	if r.Level < slog.LevelDebug {
		return nil
	}
	if b != nil {
		b.mu.Lock()
		if b.armed.Load() {
			defer b.mu.Unlock()
			if len(b.records) >= b.limit {
				b.overflow++
				return nil
			}
			b.records = append(b.records, heldRecord{h: h, ctx: context.WithoutCancel(ctx), r: r.Clone(), state: state})
			return nil
		}
		b.mu.Unlock()
	}
	pass := r.Level >= slog.Level(h.level.Load())
	if state.hasModule {
		pass = h.admit(state, r.Level)
	}
	if pass {
		return h.forward(ctx, r)
	}
	return nil
}

// unitFilterState is the filter state a unit event is judged by: the
// event's module when it names one, the handler's otherwise.
func unitFilterState(h *Handler, ev UnitEvent) filterState {
	if ev.Module != "" {
		return filterState{module: string(ev.Module), hasModule: true}
	}
	return filterState{module: h.module, hasModule: h.hasModule}
}
