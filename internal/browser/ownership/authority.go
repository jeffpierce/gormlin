package ownership

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type Authority struct {
	mu                      sync.RWMutex
	serial                  chan struct{}
	state                   seam.BrowserOwnership
	epoch                   context.Context
	epochCancel             context.CancelFunc
	eligibleAfter           time.Time
	ownerDone, previousDone <-chan struct{}
	target                  string
	generation              uint64
	operator                seam.SurfaceEndpoint
	principals              *Registry
	store                   *Store
	native                  func(context.Context, string) error
	changed                 func()
	log                     *slog.Logger
}

func New(ctx context.Context, store *Store, target string, generation uint64, operator seam.SurfaceEndpoint,
	native func(context.Context, string) error, changed func(), log *slog.Logger) (*Authority, error) {
	if store == nil || target == "" || generation == 0 {
		return nil, fmt.Errorf("browser ownership: invalid startup target or generation")
	}
	// The host operator endpoint is the primary ownership principal. Other
	// trusted ingresses (the bound Discord path) are admitted equally through
	// RegisterPrincipal once they have opened their own host endpoint.
	principals, err := newRegistry(operator)
	if err != nil {
		return nil, err
	}
	auto, after, recovered, latchCause, err := store.SettingsForStartup(ctx, target, generation, operator)
	if err != nil {
		return nil, err
	}
	epoch, cancel := context.WithCancel(context.Background())
	a := &Authority{serial: make(chan struct{}, 1), store: store, target: target, generation: generation, operator: operator, principals: principals, native: native, changed: changed, log: log, eligibleAfter: after, epoch: epoch, epochCancel: cancel,
		state: seam.BrowserOwnership{Revision: 1, State: "human", AutoAcquire: auto, Cause: "host_started"}}
	if !auto && latchCause != "" {
		a.state.Cause = "manual_latch_preserved_" + latchCause
	}
	if recovered {
		a.state.Cause = "host_started_after_legacy_idle_grant_recovery"
	}
	s := a.Snapshot()
	startupCause := s.Cause
	if err = a.persist(s, &s, startupCause); err != nil {
		cancel()
		return nil, err
	}
	a.publishIf(s, s.Revision)
	if recovered {
		log.Info("browser ownership legacy idle grant recovered", "module", "browser", "target_id", target, "generation", generation, "receipt_id", s.ReceiptID, "changed_at", s.ChangedAt)
	} else if !auto {
		log.Warn("browser ownership manual acquisition latch preserved", "module", "browser", "target_id", target, "generation", generation, "cause", latchCause, "receipt_id", s.ReceiptID, "changed_at", s.ChangedAt)
	}
	go a.watch(ctx)
	return a, nil
}

func (a *Authority) Snapshot() seam.BrowserOwnership {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return clone(a.state)
}
func (a *Authority) enter() bool {
	select {
	case a.serial <- struct{}{}:
		return true
	default:
		return false
	}
}
func (a *Authority) leave() { <-a.serial }
func (a *Authority) notify() {
	if a.changed != nil {
		a.changed()
	}
}

// Caller holds mu. Advancing an epoch cancels pending native/receipt work;
// publication of a revoked epoch can never overwrite this state.
func (a *Authority) setLocked(s seam.BrowserOwnership) {
	if s.Revision != a.state.Revision {
		a.epochCancel()
		a.epoch, a.epochCancel = context.WithCancel(context.Background())
	}
	a.state = clone(s)
}
func (a *Authority) publishIf(s seam.BrowserOwnership, expected uint64) bool {
	a.mu.Lock()
	if a.state.Revision != expected {
		a.mu.Unlock()
		return false
	}
	a.setLocked(s)
	a.mu.Unlock()
	a.notify()
	return true
}
func revoked() error { return fmt.Errorf("browser ownership: stale_or_revoked_lease") }
func (a *Authority) epochContext(revision uint64) (context.Context, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.state.Revision != revision {
		return nil, revoked()
	}
	return a.epoch, nil
}
func done(ch <-chan struct{}) bool {
	if ch == nil {
		return true
	}
	select {
	case <-ch:
		return true
	default:
		return false
	}
}
func validActor(v seam.BrowserActor) bool {
	return v.OperationID != "" && v.ConversationID != "" && v.StandingAgentID != "" && v.PrincipalID != "" && v.HostID != "" && v.EndpointID != "" && v.EndpointGeneration > 0 && v.AttachmentID != "" && v.AttachmentRevision > 0 && !v.AcceptedAt.IsZero()
}

// Acquire's serial slot orders native gate changes, but never blocks priority
// revocation. Each publication and dependency wait is bound to its own epoch.
// Admission is by registered ownership principal, so a GUI-accepted and a
// Discord-accepted operation take the identical path: the same accepted
// identity, auto-acquire latch, eligibility instant, single-owner rule and
// refusal codes. A surface withdrawn mid-lease cannot renew.
func (a *Authority) Acquire(ctx context.Context, actor seam.BrowserActor, lifetime <-chan struct{}) (func() error, error) {
	if !validActor(actor) || done(lifetime) {
		return nil, fmt.Errorf("browser ownership: missing or expired accepted identity")
	}
	principal, admitted := a.actorPrincipal(actor)
	if !admitted {
		a.log.Warn("browser ownership acquisition refused", "module", "browser", "operation_id", actor.OperationID,
			"endpoint_id", actor.EndpointID, "endpoint_generation", actor.EndpointGeneration,
			"target_id", a.target, "generation", a.generation, "revision", a.Snapshot().Revision,
			"reason", "principal_or_host_mismatch", "registered_principals", len(a.principals.Snapshot()))
		return nil, fmt.Errorf("browser ownership: principal_or_host_mismatch")
	}
	if !a.enter() {
		return nil, fmt.Errorf("browser ownership: transition_busy")
	}
	defer a.leave()
	before := a.Snapshot()
	s := clone(before)
	a.mu.RLock()
	after := a.eligibleAfter
	a.mu.RUnlock()
	if s.State == "agent" {
		if s.Owner == nil || *s.Owner != actor {
			ownerOperation := seam.OpaqueID("")
			if s.Owner != nil {
				ownerOperation = s.Owner.OperationID
			}
			return nil, a.refusal(actor, s, after, "another_operation_owns_input", fmt.Sprintf("another operation owns input (accepted operation %s currently owns browser input)", ownerOperation))
		}
		if s.ExpiresAt == nil || !time.Now().Before(*s.ExpiresAt) {
			return nil, a.refusal(actor, s, after, "lease_expired", "this browser input lease expired; the same accepted operation may retry after ownership returns to human")
		}
		expires := time.Now().UTC().Add(60 * time.Second)
		s.ExpiresAt = &expires
		if err := a.persist(before, &s, "renewed"); err != nil {
			return nil, err
		}
		if !a.publishIf(s, before.Revision) {
			return nil, revoked()
		}
		return a.guard(s.Revision, actor.OperationID), nil
	}
	if s.State != "human" {
		reason := "transition_pending"
		message := "browser ownership is " + s.State
		if s.State == "unavailable" {
			reason = "ownership_unavailable"
			message = "browser ownership is unavailable; operator/native recovery is required"
		} else {
			message = "browser ownership transition is pending; retry this accepted operation after it settles"
		}
		return nil, a.refusal(actor, s, after, reason, message)
	}
	if !s.AutoAcquire {
		if s.Resumable && s.PreviousOwner != nil && s.PreviousOwner.OperationID == actor.OperationID {
			return nil, a.refusal(actor, s, after, "operator_revoked_grant_resumable", fmt.Sprintf("browser ownership was revoked by %s; use Watch it work to resume this exact operation %s", s.Cause, actor.OperationID))
		}
		if s.Resumable && s.PreviousOwner != nil {
			return nil, a.refusal(actor, s, after, "operator_revoked_grant_other_operation", fmt.Sprintf("browser ownership was revoked by %s; use Watch it work only for displaced operation %s, or Allow agent for a new operation", s.Cause, s.PreviousOwner.OperationID))
		}
		return nil, a.refusal(actor, s, after, "operator_revoked_grant", fmt.Sprintf("browser ownership was revoked by %s; use Allow agent before sending a new operation", s.Cause))
	}
	if actor.AcceptedAt.Before(after) {
		return nil, a.refusal(actor, s, after, "accepted_before_latest_grant", fmt.Sprintf("the latest Allow agent grant applies only to operations accepted after %s; send a new human message after the grant", after.UTC().Format(time.RFC3339Nano)))
	}
	a.log.Info("browser ownership acquisition admitted", "module", "browser", "operation_id", actor.OperationID,
		"principal_kind", principal.Kind, "endpoint_id", actor.EndpointID, "endpoint_generation", actor.EndpointGeneration,
		"target_id", a.target, "generation", a.generation, "revision", before.Revision)
	s.Revision++
	s.State = "transition"
	s.Owner = &actor
	s.Cause = "acquiring"
	s.Resumable = false
	a.mu.Lock()
	if a.state.Revision != before.Revision {
		a.mu.Unlock()
		return nil, revoked()
	}
	a.ownerDone = lifetime
	a.setLocked(s)
	a.mu.Unlock()
	a.notify()
	if err := a.persist(before, &s, "acquiring"); err != nil {
		return nil, a.fail(s, err)
	}
	if err := a.nativeEpoch(ctx, s.Revision, string(actor.StandingAgentID)); err != nil {
		return nil, a.fail(s, err)
	}
	if err := a.finishAgent(s, "acquired"); err != nil {
		return nil, err
	}
	return a.guard(s.Revision, actor.OperationID), nil
}

func (a *Authority) finishAgent(s seam.BrowserOwnership, cause string) error {
	before := a.Snapshot()
	if before.Revision != s.Revision {
		return revoked()
	}
	a.mu.RLock()
	ended := done(a.ownerDone)
	a.mu.RUnlock()
	if ended {
		return a.fail(s, fmt.Errorf("browser ownership: operation ended during acquisition"))
	}
	expires := time.Now().UTC().Add(60 * time.Second)
	s.State = "agent"
	s.ExpiresAt = &expires
	s.EffectUncertain = false
	if err := a.persist(before, &s, cause); err != nil {
		return a.fail(s, err)
	}
	if !a.publishIf(s, s.Revision) {
		return revoked()
	}
	return nil
}
func (a *Authority) guard(revision uint64, op seam.OpaqueID) func() error {
	return func() error {
		a.mu.RLock()
		defer a.mu.RUnlock()
		s := a.state
		if s.State != "agent" || s.Revision != revision || s.Owner == nil || s.Owner.OperationID != op || s.ExpiresAt == nil || !time.Now().Before(*s.ExpiresAt) || done(a.ownerDone) {
			return revoked()
		}
		return nil
	}
}

// Pass the displayed revision to fence admission as well as queued execution.
// The zero-argument form preserves existing callers while capturing now.
func (a *Authority) HumanGuard(expected ...uint64) func() error {
	revision := a.Snapshot().Revision
	if len(expected) > 0 {
		revision = expected[0]
	}
	return func() error {
		a.mu.RLock()
		defer a.mu.RUnlock()
		if a.state.State != "human" || a.state.Revision != revision {
			return fmt.Errorf("browser ownership: human_does_not_own_input")
		}
		return nil
	}
}
