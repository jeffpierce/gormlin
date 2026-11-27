package diag

import "context"

// ContextWithUnit returns ctx carrying u, so work that runs later on a
// different context (another goroutine, a queue's worker) starts its child
// units under u. StartUnit already returns a ctx carrying the unit it starts;
// this is for the owner who keeps the handle and hands the work on, where the
// context that started the unit must not travel (its cancellation, its other
// values). A nil ctx is treated as context.Background; a nil u returns ctx
// unchanged.
func ContextWithUnit(ctx context.Context, u *Unit) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if u == nil {
		return ctx
	}
	return context.WithValue(ctx, unitKey{}, u)
}
