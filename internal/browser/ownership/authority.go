package ownership

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/statewatch"
)

type Authority struct {
	mu                      sync.RWMutex
	commitMu                sync.Mutex
	serial                  chan struct{}
	state                   seam.BrowserOwnership
	epoch                   context.Context
	epochCancel             context.CancelFunc
	grant                   uint64                       // Allow agent grants this run (grant_order.go)
	seen                    map[seam.OpaqueID]grantSight // operations that asked, by the grant they asked under
	tookOver                *operatorMark                // the person's last control while an agent drove (operator_mark.go)
	ownerDone, previousDone <-chan struct{}
	target                  string
	generation              uint64
	operator                seam.SurfaceEndpoint
	store                   *Store
	native                  func(context.Context, string) error
	changed                 func()
	log                     *slog.Logger
	latchIntent             *latchIntent
	latchRevision           uint64
	latchStatusRevision     uint64
	latchCommitted          uint64
	latchFailure            string
	latchKnown              bool
	latchWake               chan struct{}
	latchStop               chan struct{}
	latchDone               chan struct{}
	watchDone               chan struct{}
	watchWake               *statewatch.Signal // raised by notify, and by leave when watchDeferred
	watchDeferred           atomic.Bool        // the watch found the serial slot busy
	lifeCancel              context.CancelFunc
	closeOnce               sync.Once
	closeErr                error
	closeRetryMu            sync.Mutex
	closeObserved           bool
	closeNativeCleared      bool
	closing                 bool
	operations              sync.WaitGroup
}

func New(ctx context.Context, store *Store, target string, generation uint64, operator seam.SurfaceEndpoint,
	native func(context.Context, string) error, changed func(), log *slog.Logger) (*Authority, error) {
	if store == nil || target == "" || generation == 0 {
		return nil, fmt.Errorf("browser ownership: invalid startup target or generation")
	}
	auto, err := store.Settings(ctx)
	if err != nil {
		return nil, err
	}
	epoch, cancel := context.WithCancel(context.Background())
	lifeCtx, lifeCancel := context.WithCancel(ctx)
	a := &Authority{serial: make(chan struct{}, 1), store: store, target: target, generation: generation, operator: operator, native: native, changed: changed, log: log, seen: map[seam.OpaqueID]grantSight{}, epoch: epoch, epochCancel: cancel, latchKnown: true, latchStatusRevision: 1,
		latchWake: make(chan struct{}, 1), latchStop: make(chan struct{}), latchDone: make(chan struct{}), watchDone: make(chan struct{}), lifeCancel: lifeCancel,
		watchWake: statewatch.NewSignal(),
		state:     seam.BrowserOwnership{Revision: 1, State: "human", AutoAcquire: auto, Cause: "host_started"}}
	s := a.Snapshot()
	startupCause := s.Cause
	if err = a.persist(s, &s, startupCause); err != nil {
		cancel()
		lifeCancel()
		return nil, err
	}
	a.publishIf(s, s.Revision)
	go func() {
		defer close(a.watchDone)
		a.watch(lifeCtx)
	}()
	go a.runLatchWriter()
	return a, nil
}

func (a *Authority) Snapshot() seam.BrowserOwnership {
	a.mu.RLock()
	defer a.mu.RUnlock()
	s := clone(a.state)
	s.LatchDurability = a.latchDurabilityLocked()
	s.LatchDurabilityRevision = a.latchStatusRevision
	return s
}

func (a *Authority) latchDurabilityLocked() seam.BrowserLatchDurability {
	if !a.latchKnown {
		return seam.BrowserLatchUnknown
	}
	if a.latchIntent == nil {
		return seam.BrowserLatchSaved
	}
	if a.latchCommitted == a.latchIntent.revision {
		// A committed intent certifies only the value and eligibility it wrote.
		// A caller must stage changed persistent inputs before publishing them;
		// this guard also keeps a missed stage from appearing as a saved choice.
		if a.latchIntent.auto != a.state.AutoAcquire {
			return seam.BrowserLatchPending
		}
		return seam.BrowserLatchSaved
	}
	if a.latchIntent != nil && a.latchCommitted != a.latchIntent.revision {
		if !a.intentCurrentLocked(*a.latchIntent) {
			// The pending write must first be rebased onto the newest state;
			// any failure recorded for the superseded revision is not current.
			return seam.BrowserLatchPending
		}
		if a.latchFailure != "" {
			return seam.BrowserLatchFailed
		}
		return seam.BrowserLatchPending
	}
	return seam.BrowserLatchSaved
}
func (a *Authority) enter() bool {
	select {
	case a.serial <- struct{}{}:
		return true
	default:
		return false
	}
}

// leave frees the serial slot and wakes the watch if it found the slot busy.
func (a *Authority) leave() {
	<-a.serial
	if a.watchDeferred.Swap(false) {
		a.watchWake.Raise()
	}
}

// notify reports an ownership change to the host and to the watch.
func (a *Authority) notify() {
	a.watchWake.Raise()
	if a.changed != nil {
		a.changed()
	}
}

// Caller holds mu. Advancing an epoch cancels pending native/receipt work;
// publication of a revoked epoch can never overwrite this state.
func (a *Authority) setLocked(s seam.BrowserOwnership) {
	// This sequence orders snapshots whose owner CAS revision is unchanged,
	// including transition settlement and latch durability completion.
	a.latchStatusRevision++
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
	return v.OperationID != "" && v.ConversationID != "" && v.StandingAgentID != "" && !v.AcceptedAt.IsZero()
}
