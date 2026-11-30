package provider

import (
	"context"
	"errors"
	"sync"
	"time"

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
	// Record is shared with the adapter attempts that run under this owner
	// attempt (EndAttempt); nil means the owner holds none.
	Record *AttemptRecord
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
// A dispatch that runs outside the retry loop names itself through
// WithDispatchIdentity, and its attempts record that the same way.
func NoteHTTPAttempt(ctx context.Context, u *diag.Unit) {
	revision := ""
	if a, ok := HTTPAttemptFrom(ctx); ok {
		u.Set("owner_attempt", a.Attempt)
		revision = a.ConfigRevision
	}
	if id, ok := ctx.Value(dispatchIdentityKey{}).(DispatchIdentity); ok {
		u.Set("dispatch_purpose", id.Purpose)
		if id.RequestedBy != "" {
			u.Set("requested_by", redacted(id.RequestedBy))
		}
		if revision == "" {
			revision = id.ConfigRevision
		}
	}
	if revision != "" {
		u.Set("config_revision", revision)
	}
}

// DispatchIdentity names a provider dispatch that runs outside the turn's
// retry loop (an MCP server's sampling request): what it is for, who asked,
// and the configuration revision the turn runs under, so its attempt events
// stand alone.
type DispatchIdentity struct {
	Purpose        string // a Gormlin constant, such as "mcp_sampling"
	RequestedBy    string // the configured server name; redacted when recorded
	ConfigRevision string
}

type dispatchIdentityKey struct{}

// WithDispatchIdentity marks ctx as running the dispatch id names. It also
// detaches ctx from any retry owner above it: a sampling request runs inside a
// tool call of a turn whose own attempt is still open, and its attempts are
// not that owner's to count, hold or settle.
func WithDispatchIdentity(ctx context.Context, id DispatchIdentity) context.Context {
	ctx = context.WithValue(ctx, httpAttemptKey{}, nil)
	return context.WithValue(ctx, dispatchIdentityKey{}, id)
}

// EndAttempt ends an adapter's attempt unit; defer it directly in place of
// unit.End(&err), with out and err the adapter's named results. Outside a
// retry owner, or for an attempt the owner would not retry, it ends the unit
// at once. When the owner (internal/message, dispatch_http_retry.go) would
// classify the failure as retryable, the unit is held, still open, on the
// owner's AttemptRecord: the owner settles it once it has decided, superseded
// if the failure was retried and with its own outcome if retries stopped, so
// no event claims a supersession that did not happen. replayed, when it
// reports true, is an attempt the adapter itself replays (an Anthropic
// documented fix): that attempt is settled already and ends at once.
func EndAttempt(ctx context.Context, u *diag.Unit, binding seam.BindingCoordinate, out *seam.DispatchOutcome, errp *error, replayed *bool) {
	if p := recover(); p != nil {
		func() {
			defer u.End(errp) // records the panic as failed and re-raises it
			panic(p)
		}()
		return
	}
	a, ok := HTTPAttemptFrom(ctx)
	if ok && a.Record != nil {
		a.Record.ran(u)
	}
	// A local dispatch callback failed before the send. Record its safe
	// cause rather than letting error-chain formatting expose storage details
	// or letting a storage timeout masquerade as a transport failure.
	if errp != nil {
		if cause, blocked := ProviderDispatchBlocked(*errp); blocked {
			u.SetOutcome(seam.UnitOutcomeFailed)
			u.SetEffect(seam.EffectNone)
			u.SetCause(cause)
			if out != nil {
				started := false
				out.Started = &started
			}
			u.End(errp)
			return
		}
	}
	if !ok || a.Record == nil || errp == nil || *errp == nil || (replayed != nil && *replayed) {
		u.End(errp)
		return
	}
	started := a.OutputStarted == nil || a.OutputStarted()
	var outcome seam.DispatchOutcome
	if out != nil {
		outcome = *out
	}
	failure, retryable := ClassifyHTTPRetry(binding, outcome, *errp, started)
	if !retryable {
		u.End(errp)
		return
	}
	u.Set("retry_owner", a.Owner)
	u.Set("retry_classification", failure.Cause)
	a.Record.hold(u, *errp)
}

// ProviderDispatchBlocked reports a typed local callback failure that stopped
// the adapter before sending its request. The cause is safe to record without
// walking the wrapped local error, which remains available to the caller.
func ProviderDispatchBlocked(err error) (seam.Cause, bool) {
	var blocked interface{ ProviderDispatchBlockedCause() (seam.Cause, bool) }
	if errors.As(err, &blocked) {
		return blocked.ProviderDispatchBlockedCause()
	}
	return seam.Cause{}, false
}

// AttemptRecord is what the retry owner and the adapter attempts under it
// share for one owner attempt: whether an instrumented adapter ran at all, and
// the attempt units held for the owner's decision.
type AttemptRecord struct {
	mu      sync.Mutex
	started int
	last    *diag.Unit // the latest adapter attempt that ran
	held    []heldAttempt
}

type heldAttempt struct {
	u   *diag.Unit
	err error
	at  time.Time // when the adapter finished; the rest is the owner's hold
}

func (r *AttemptRecord) ran(u *diag.Unit) {
	r.mu.Lock()
	r.started++
	r.last = u
	r.mu.Unlock()
}

func (r *AttemptRecord) hold(u *diag.Unit, err error) {
	r.mu.Lock()
	r.held = append(r.held, heldAttempt{u: u, err: err, at: time.Now()})
	r.mu.Unlock()
}

// AdapterRan reports whether an adapter attempt unit ran under this owner
// attempt, so its event exists and can be the outcome of record.
func (r *AttemptRecord) AdapterRan() bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.started > 0
}

// FailureRef is the reference to the event the latest adapter attempt under
// this owner attempt wrote, when that event is one an operator sees
// (diag.Unit.FailureRef: must-record with a cause, such as a failure, or a
// superseded attempt with its send unknown): zero while that attempt is still
// held or open, and for any other end. An owner that ends because of it names
// it (SetCauseFrom when it takes that cause, LinkCause when it keeps its
// own), so the cause pages once.
func (r *AttemptRecord) FailureRef() diag.CauseRef {
	if r == nil {
		return diag.CauseRef{}
	}
	r.mu.Lock()
	last := r.last
	r.mu.Unlock()
	return last.FailureRef()
}

// Settle ends every held attempt with the owner's decision: superseded when
// retried is true, otherwise with the outcome its own error gives it (the
// actual failure, written at its own severity). The owner calls it with
// retried true only once the next attempt is actually going out, so a Stop
// during the wait leaves the failure as the outcome. The time held for the
// decision is its own stage (held_for_owner), so the attempt's own stages
// still say how long the HTTP exchange took. It is safe to call more than
// once; later calls find nothing held.
func (r *AttemptRecord) Settle(retried bool, decision string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	held := r.held
	r.held = nil
	r.mu.Unlock()
	for _, h := range held {
		h.u.Set("retry_decision", decision)
		h.u.AddStage("held_for_owner", time.Since(h.at))
		if retried {
			h.u.SetOutcome(seam.UnitOutcomeSuperseded)
		}
		err := h.err
		h.u.End(&err)
	}
}
