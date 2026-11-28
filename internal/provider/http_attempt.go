package provider

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// HTTPAttempt is what the message retry authority (internal/message,
// dispatch_http_retry.go) tells an adapter about the attempt it is running:
// its own unit is the adapter unit's parent, it decides whether a failure is
// retried, and it read the configuration revision the turn runs under.
type HTTPAttempt struct {
	// Owner is the owner unit's unit_kind (message.provider_attempt).
	Owner string
	// Attempt counts the owner's attempts from 1.
	Attempt int
	// ConfigRevision is the revision the turn was admitted under.
	ConfigRevision string
	// OutputStarted reports whether this attempt streamed reply output; the
	// owner never retries once it did. Nil means unknown, read as started.
	OutputStarted func() bool
}

type httpAttemptKey struct{}

// WithHTTPAttempt marks ctx as running under a, for the adapters below it.
func WithHTTPAttempt(ctx context.Context, a HTTPAttempt) context.Context {
	return context.WithValue(ctx, httpAttemptKey{}, a)
}

// HTTPAttemptFrom returns the attempt ctx runs under, if any.
func HTTPAttemptFrom(ctx context.Context) (HTTPAttempt, bool) {
	a, ok := ctx.Value(httpAttemptKey{}).(HTTPAttempt)
	return a, ok
}

// NoteHTTPAttempt records on an adapter's own attempt unit the owner's attempt
// number and the configuration revision, so every attempt the adapter makes
// (a documented replay included) names the revision it ran under.
func NoteHTTPAttempt(ctx context.Context, u *diag.Unit) {
	a, ok := HTTPAttemptFrom(ctx)
	if !ok {
		return
	}
	u.Set("owner_attempt", a.Attempt)
	if a.ConfigRevision != "" {
		u.Set("config_revision", a.ConfigRevision)
	}
}

// HandOffRetryable runs after the adapter has settled its attempt and before
// its unit ends. When the retry authority owns the attempt and would classify
// this failure as retryable, the adapter's unit ends superseded rather than
// failed: the owner's unit (its parent) records the actual HTTP failure and
// whether it was retried, and writes the one ERROR if retries stop. The cause
// the adapter set stays on its own event.
func HandOffRetryable(ctx context.Context, u *diag.Unit, binding seam.BindingCoordinate, out seam.DispatchOutcome, err error) {
	a, ok := HTTPAttemptFrom(ctx)
	if !ok || err == nil {
		return
	}
	started := a.OutputStarted == nil || a.OutputStarted()
	failure, retryable := ClassifyHTTPRetry(binding, out, err, started)
	if !retryable {
		return
	}
	u.SetOutcome(seam.UnitOutcomeSuperseded)
	u.Set("retry_owner", a.Owner)
	u.Set("retry_classification", failure.Cause)
}
