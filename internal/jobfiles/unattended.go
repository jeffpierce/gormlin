package jobfiles

import "context"

type unattendedDeleteKey struct{}

// WithUnattendedDelete marks ctx as the context of a deletion no person asked for in that moment (the
// storage sweep). A delete guard that lets a person's own explicit delete proceed with only a log line
// (for example a child result the parent never received) refuses when it sees this mark: a timer never
// destroys the only copy of an undelivered result.
func WithUnattendedDelete(ctx context.Context) context.Context {
	return context.WithValue(ctx, unattendedDeleteKey{}, true)
}

// UnattendedDelete reports whether ctx carries WithUnattendedDelete.
func UnattendedDelete(ctx context.Context) bool {
	on, _ := ctx.Value(unattendedDeleteKey{}).(bool)
	return on
}
