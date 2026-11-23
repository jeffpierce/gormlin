package onboardinglocal

import (
	"context"
	"strconv"
	"sync"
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
	mu    sync.Mutex
	items map[string]any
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
// not finish in time. A read nobody can stand in for fails with the cause.
func setupReadAnsweredStale[T any](m *Manager, key string, waited time.Duration, fallback func() (T, bool)) (T, error) {
	if value, ok := fallback(); ok {
		m.log.Warn("onboarding setup read answered from the last result; the read is still running", "module", "onboarding.local",
			"read", key, "waited_ms", waited.Milliseconds(), "cause_type", "setup_read_slow")
		return value, nil
	}
	var zero T
	m.log.Warn("onboarding setup read did not finish and nothing earlier exists", "module", "onboarding.local",
		"read", key, "waited_ms", waited.Milliseconds(), "cause_type", "setup_read_slow")
	return zero, unavailableSetupStorage()
}

func runSetupRead[T any](m *Manager, ctx context.Context, slot *bool, key string, fallback func() (T, bool), read func(context.Context) (T, error)) (T, error) {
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
			return setupReadAnsweredStale(m, key, time.Since(started), fallback)
		case <-time.After(25 * time.Millisecond):
		}
	}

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
		return setupReadAnsweredStale(m, key, time.Since(started), fallback)
	}
}

func (m *Manager) ReadSetupForPrincipal(ctx context.Context, principal seam.OpaqueID, operationID string) (seam.LocalModelSnapshot, error) {
	key := "read|" + string(principal) + "|" + operationID
	return runSetupRead(m, ctx, &m.setupReadWorker, key,
		func() (seam.LocalModelSnapshot, bool) {
			return lastGoodSetupRead[seam.LocalModelSnapshot](&m.setupGood, key)
		},
		func(readCtx context.Context) (seam.LocalModelSnapshot, error) {
			return m.readSetupForPrincipalOwned(readCtx, principal, operationID)
		})
}

func (m *Manager) ListSetupJobsForPrincipal(ctx context.Context, principal seam.OpaqueID, cursor string, limit int) (seam.LocalModelSetupJobsPage, error) {
	key := "list|" + string(principal) + "|" + cursor + "|" + strconv.Itoa(limit)
	return runSetupRead(m, ctx, &m.setupListWorker, key,
		func() (seam.LocalModelSetupJobsPage, bool) {
			if page, ok := lastGoodSetupRead[seam.LocalModelSetupJobsPage](&m.setupGood, key); ok {
				return page, true
			}
			// Nothing was ever read: an empty first page now, the real one next poll.
			return seam.LocalModelSetupJobsPage{SchemaVersion: seam.OnboardingLocalModelsSchema, Jobs: []seam.LocalModelSetupJob{}}, cursor == ""
		},
		func(readCtx context.Context) (seam.LocalModelSetupJobsPage, error) {
			return m.listSetupJobsForPrincipalOwned(readCtx, principal, cursor, limit)
		})
}
