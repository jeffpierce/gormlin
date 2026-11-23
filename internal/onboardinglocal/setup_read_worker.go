package onboardinglocal

import (
	"context"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// One retained worker per read kind bounds synchronous filesystem work. A
// caller waits setupReadResponseWait for it; a read that takes longer is
// answered from the last good result while the worker keeps going (up to
// setupReadWorkerLimit) and stores its answer for the next read. The slot stays
// occupied until the worker exits, including when the filesystem is stuck.
const (
	setupReadResponseWait = 4 * time.Second
	setupReadWorkerLimit  = 60 * time.Second
)

type setupReadResult[T any] struct {
	value T
	err   error
}

// setupLastGood keeps the last good answer of each read, by request.
type setupLastGood struct {
	mu        sync.Mutex
	items     map[string]any
	emptyNote bool
}

// noteEmptyAnswer reports whether this is the first empty first-read answer of the boot.
func (g *setupLastGood) noteEmptyAnswer() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	first := !g.emptyNote
	g.emptyNote = true
	return first
}

func (g *setupLastGood) put(key string, value any) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.items == nil || len(g.items) >= 64 {
		g.items = make(map[string]any)
	}
	g.items[key] = value
}

func lastGoodSetupRead[T any](g *setupLastGood, key string) (T, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	value, ok := g.items[key].(T)
	return value, ok
}

// setupReadAnsweredStale logs and returns the stand-in for a read that could
// not finish in time: the last good result, or, on the first read of the boot
// when none exists, an empty answer built by empty (the caller marks it "ask
// again"). The finished read stores its result for the next one.
func setupReadAnsweredStale[T any](m *Manager, key string, waited time.Duration, fallback func() (T, bool), empty func() T) (T, error) {
	if value, ok := fallback(); ok {
		m.log.Warn("onboarding setup read answered from the last result; the read is still running", "module", "onboarding.local",
			"read", key, "waited_ms", waited.Milliseconds(), "cause_type", "setup_read_slow")
		return value, nil
	}
	if m.setupGood.noteEmptyAnswer() {
		m.log.Info("onboarding setup first read still running; answered empty", "module", "onboarding.local",
			"read", key, "waited_ms", waited.Milliseconds(), "cause_type", "setup_read_first")
	}
	return empty(), nil
}

// Empty first answers carry the host's existing "ask again" signals: a list page
// that is not exact, a snapshot with configuration_error setup_read_running. Neither is an error.
// (Not setup_release_pending: the onboarding panel reads that as 'review a pending release'.)
func emptySetupSnapshot() seam.LocalModelSnapshot {
	return seam.LocalModelSnapshot{SchemaVersion: seam.OnboardingLocalModelsSchema, Models: []seam.LocalModel{}, ConfigurationError: "setup_read_running"}
}

func emptySetupPage() seam.LocalModelSetupJobsPage {
	return seam.LocalModelSetupJobsPage{SchemaVersion: seam.OnboardingLocalModelsSchema, Jobs: []seam.LocalModelSetupJob{}}
}
func runSetupRead[T any](m *Manager, ctx context.Context, slot *bool, key string, fallback func() (T, bool), empty func() T, read func(context.Context) (T, error)) (T, error) {
	var zero T
	if ctx == nil {
		return zero, unavailableSetupStorage()
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	started := time.Now()
	deadline := time.NewTimer(setupReadResponseWait)
	defer deadline.Stop()
	for {
		m.mu.Lock()
		if m.closed {
			m.mu.Unlock()
			return zero, unavailableSetupStorage()
		}
		if !*slot {
			*slot = true
			m.wg.Add(1)
			m.mu.Unlock()
			break
		}
		m.mu.Unlock()
		// An earlier read of this kind is still running: wait for it, as
		// the answer will be the one this caller wants too.
		select {
		case <-ctx.Done():
			return zero, ctx.Err()
		case <-deadline.C:
			return setupReadAnsweredStale(m, key, time.Since(started), fallback, empty)
		case <-time.After(25 * time.Millisecond):
		}
	}

	// answeredStale is set when the caller gave up waiting and answered from the last result (or empty): the worker
	// then pushes the global scope when it finishes, so the page reads the real answer without a timer.
	var answeredStale atomic.Bool
	workerCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), setupReadWorkerLimit)
	stopWatch := context.AfterFunc(m.ctx, cancel)
	results := make(chan setupReadResult[T], 1)
	go func() {
		defer m.wg.Done()
		defer cancel()
		defer stopWatch()
		var reply setupReadResult[T]
		defer func() {
			if recover() != nil {
				reply = setupReadResult[T]{err: unavailableSetupStorage()}
				m.log.Warn("onboarding setup read worker failed", "module", "onboarding.local", "cause_type", "setup_storage_unavailable")
			}
			m.mu.Lock()
			*slot = false
			m.mu.Unlock()
			results <- reply
			if answeredStale.Load() {
				m.pushLateSetupRead(key)
			}
		}()
		reply.value, reply.err = read(workerCtx)
		if reply.err == nil {
			m.setupGood.put(key, reply.value)
		}
	}()
	select {
	case reply := <-results:
		return reply.value, reply.err
	case <-ctx.Done():
		return zero, ctx.Err()
	case <-deadline.C:
		answeredStale.Store(true)
		// The worker may have finished between the deadline and the flag: its reply is then the answer.
		select {
		case reply := <-results:
			return reply.value, reply.err
		default:
		}
		return setupReadAnsweredStale(m, key, time.Since(started), fallback, empty)
	}
}

// pushLateSetupRead tells pages that an answer given as stale or empty now has a real result.
// It runs on the worker after the slot is released and holds no lock.
func (m *Manager) pushLateSetupRead(key string) {
	defer func() {
		if recover() != nil {
			m.log.Error("onboarding setup late read notification failed", "module", "onboarding.local", "read", key)
		}
	}()
	m.log.Info("onboarding setup read finished after a stale answer; pushing", "module", "onboarding.local", "read", key, "cause_type", "setup_read_late")
	m.changedGlobal()
}

func (m *Manager) ReadSetupForPrincipal(ctx context.Context, principal seam.OpaqueID, operationID string) (seam.LocalModelSnapshot, error) {
	key := "read|" + string(principal) + "|" + operationID
	return runSetupRead(m, ctx, &m.setupReadWorker, key,
		func() (seam.LocalModelSnapshot, bool) {
			return lastGoodSetupRead[seam.LocalModelSnapshot](&m.setupGood, key)
		},
		emptySetupSnapshot,
		func(readCtx context.Context) (seam.LocalModelSnapshot, error) {
			return m.readSetupForPrincipalOwned(readCtx, principal, operationID)
		})
}

func (m *Manager) ListSetupJobsForPrincipal(ctx context.Context, principal seam.OpaqueID, cursor string, limit int) (seam.LocalModelSetupJobsPage, error) {
	key := "list|" + string(principal) + "|" + cursor + "|" + strconv.Itoa(limit)
	return runSetupRead(m, ctx, &m.setupListWorker, key,
		func() (seam.LocalModelSetupJobsPage, bool) {
			return lastGoodSetupRead[seam.LocalModelSetupJobsPage](&m.setupGood, key)
		},
		emptySetupPage,
		func(readCtx context.Context) (seam.LocalModelSetupJobsPage, error) {
			return m.listSetupJobsForPrincipalOwned(readCtx, principal, cursor, limit)
		})
}
