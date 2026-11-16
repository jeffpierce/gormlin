package onboardinglocal

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// One retained worker per read kind bounds synchronous filesystem and Jobs waits.
// An expired caller discards the result; the slot remains occupied until the
// worker actually exits, including when the underlying filesystem is stuck.
const setupReadResponseWait = 4 * time.Second

type setupReadResult[T any] struct {
	value T
	err   error
}

func runSetupRead[T any](m *Manager, ctx context.Context, slot *bool, read func(context.Context) (T, error)) (T, error) {
	var zero T
	if ctx == nil {
		return zero, unavailableSetupStorage()
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	m.mu.Lock()
	if m.closed || *slot {
		m.mu.Unlock()
		return zero, unavailableSetupStorage()
	}
	*slot = true
	m.wg.Add(1)
	m.mu.Unlock()

	readCtx, cancel := context.WithTimeout(ctx, setupReadResponseWait)
	defer cancel()
	results := make(chan setupReadResult[T], 1)
	go func() {
		defer m.wg.Done()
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
		reply.value, reply.err = read(readCtx)
	}()
	select {
	case reply := <-results:
		if err := readCtx.Err(); err != nil {
			if ctx.Err() != nil {
				return zero, ctx.Err()
			}
			return zero, unavailableSetupStorage()
		}
		return reply.value, reply.err
	case <-readCtx.Done():
		if ctx.Err() != nil {
			return zero, ctx.Err()
		}
		return zero, unavailableSetupStorage()
	}
}

func (m *Manager) ReadSetupForPrincipal(ctx context.Context, principal seam.OpaqueID, operationID string) (seam.LocalModelSnapshot, error) {
	return runSetupRead(m, ctx, &m.setupReadWorker, func(readCtx context.Context) (seam.LocalModelSnapshot, error) {
		return retryChangedSetupRead(m, readCtx, "read_setup", func(s seam.LocalModelSnapshot) bool { return s.ConfigurationError == "setup_history_unconfirmed" },
			func(attemptCtx context.Context) (seam.LocalModelSnapshot, error) {
				return m.readSetupForPrincipalOwned(attemptCtx, principal, operationID)
			})
	})
}

func (m *Manager) ListSetupJobsForPrincipal(ctx context.Context, principal seam.OpaqueID, cursor string, limit int) (seam.LocalModelSetupJobsPage, error) {
	return runSetupRead(m, ctx, &m.setupListWorker, func(readCtx context.Context) (seam.LocalModelSetupJobsPage, error) {
		return retryChangedSetupRead(m, readCtx, "list_setup_jobs", func(p seam.LocalModelSetupJobsPage) bool { return p.ConfigurationError == "setup_history_unconfirmed" },
			func(attemptCtx context.Context) (seam.LocalModelSetupJobsPage, error) {
				return m.listSetupJobsForPrincipalOwned(attemptCtx, principal, cursor, limit)
			})
	})
}
