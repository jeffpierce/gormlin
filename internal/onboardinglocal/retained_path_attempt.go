package onboardinglocal

import "context"

// A path stays registered while a callback or filesystem removal is running.
// Callers join the same attempt; a failed attempt may be retried later.
type retainedPathAttempt struct {
	done  chan struct{}
	ok    bool
	owner *operation
}

func (m *Manager) beginRetainedPath(path string) *retainedPathAttempt {
	m.mu.Lock()
	defer m.mu.Unlock()
	if task := m.pathAttempts[path]; task != nil {
		return task
	}
	if _, retained := m.retainedPaths[path]; !retained {
		task := &retainedPathAttempt{done: make(chan struct{}), ok: true}
		close(task.done)
		return task
	}
	if m.pathAttempts == nil {
		m.pathAttempts = make(map[string]*retainedPathAttempt)
	}
	op := m.retainedPaths[path]
	if op != nil && op.setupAggregateFence != nil {
		task := &retainedPathAttempt{done: make(chan struct{}), owner: op}
		close(task.done)
		return task
	}
	task := &retainedPathAttempt{done: make(chan struct{}), owner: op}
	m.pathAttempts[path] = task
	m.bumpSetupProjection()
	go func() {
		defer m.tryFinishStateProducers()
		ok := m.retryRetainedPath(path)
		_ = m.persistSetup(op)
		m.mu.Lock()
		task.ok = ok
		if op != nil {
			m.changedOperation(op)
		}
		delete(m.pathAttempts, path)
		m.bumpSetupProjection()
		close(task.done)
		m.mu.Unlock()
		m.maybeReleaseSetupLease(op)
	}()
	return task
}

func (m *Manager) waitRetainedPath(ctx context.Context, path string) bool {
	return m.waitRetainedPaths(ctx, []string{path}) == 0
}

func (m *Manager) waitRetainedPaths(ctx context.Context, paths []string) int {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, ownedCleanupWait)
	defer cancel()
	tasks := make([]*retainedPathAttempt, 0, len(paths))
	for _, path := range paths {
		if ctx.Err() != nil {
			return len(paths)
		}
		tasks = append(tasks, m.beginRetainedPath(path))
	}
	unresolved := 0
	for _, task := range tasks {
		select {
		case <-task.done:
			if !task.ok {
				unresolved++
			}
		case <-ctx.Done():
			select {
			case <-task.done:
				if !task.ok {
					unresolved++
				}
			default:
				unresolved++
			}
		}
	}
	return unresolved
}
