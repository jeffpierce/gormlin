package diag

import (
	"context"
	"log/slog"
)

// Dispatch correlates one requested action with the receipt a lower layer
// writes immediately before that action's native effect. The layer that owns
// the action names it; layers below may add their own identity (handle, target
// generation) without knowing the action's arguments.
//
// Attrs carry validated scalars only. Never put typed text, page content, URL
// query strings, selectors, or secrets here: every attr is written verbatim
// into a durable receipt.
type Dispatch struct {
	ID     string
	Action string
	Attrs  []slog.Attr
}

type dispatchKey struct{}

// WithDispatch attaches d to ctx. The attrs slice is copied so a caller's later
// mutation cannot change an already-issued receipt.
func WithDispatch(ctx context.Context, d Dispatch) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	d.Attrs = append([]slog.Attr(nil), d.Attrs...)
	return context.WithValue(ctx, dispatchKey{}, d)
}

// DispatchFrom returns the dispatch attached to ctx, if any.
func DispatchFrom(ctx context.Context) (Dispatch, bool) {
	if ctx == nil {
		return Dispatch{}, false
	}
	d, ok := ctx.Value(dispatchKey{}).(Dispatch)
	return d, ok && d.ID != ""
}

// WithDispatchAttrs appends attrs to the dispatch already attached to ctx. With
// no dispatch attached it returns ctx unchanged: a lower layer never invents an
// action it was not asked to perform.
func WithDispatchAttrs(ctx context.Context, attrs ...slog.Attr) context.Context {
	d, ok := DispatchFrom(ctx)
	if !ok || len(attrs) == 0 {
		return ctx
	}
	merged := make([]slog.Attr, 0, len(d.Attrs)+len(attrs))
	merged = append(append(merged, d.Attrs...), attrs...)
	d.Attrs = merged
	return context.WithValue(ctx, dispatchKey{}, d)
}
