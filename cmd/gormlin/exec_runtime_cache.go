package main

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
	toolsexec "github.com/jeffpierce/gormlin/internal/tools/exec"
)

// execRuntimeCache stores immutable derived tables by their canonical config
// revision. Config snapshots remain the only desired-state authority.
type execRuntimeCache struct {
	config *config.Authority
	log    *slog.Logger
	mu     sync.RWMutex
	build  sync.Mutex
	byRev  map[uint64]execRuntimeEntry
}

type execRuntimeEntry struct {
	table toolsexec.Table
	state seam.ExecRuntimeSnapshot
}

func newExecRuntimeCache(authority *config.Authority, log *slog.Logger) *execRuntimeCache {
	if log == nil {
		log = slog.Default()
	}
	return &execRuntimeCache{config: authority, log: log, byRev: make(map[uint64]execRuntimeEntry)}
}

func (c *execRuntimeCache) prime(snapshot config.Snapshot) error {
	_, err := c.ensure(context.Background(), snapshot)
	return err
}

func (c *execRuntimeCache) resolve(ctx context.Context, revision seam.ConfigRevision) (toolsexec.Table, error) {
	n, err := strconv.ParseUint(revision.String(), 10, 64)
	if err != nil || n == 0 {
		return toolsexec.Table{}, fmt.Errorf("accepted configuration revision is invalid")
	}
	if entry, ok := c.cached(n); ok {
		return entry.table, nil
	}
	if c.config == nil {
		return toolsexec.Table{}, fmt.Errorf("configuration revision reader is unavailable")
	}
	snapshot, err := c.config.ReadRevision(ctx, n)
	if err != nil {
		return toolsexec.Table{}, err
	}
	entry, err := c.ensure(ctx, snapshot)
	if err != nil {
		return toolsexec.Table{}, err
	}
	return entry.table, nil
}

func (c *execRuntimeCache) readState(ctx context.Context, revision uint64) (seam.ExecRuntimeSnapshot, error) {
	if revision == 0 {
		return seam.ExecRuntimeSnapshot{}, fmt.Errorf("configuration revision is unavailable")
	}
	if entry, ok := c.cached(revision); ok {
		return cloneExecRuntimeSnapshot(entry.state), nil
	}
	if c.config == nil {
		return seam.ExecRuntimeSnapshot{}, fmt.Errorf("configuration revision reader is unavailable")
	}
	snapshot, err := c.config.ReadRevision(ctx, revision)
	if err != nil {
		return seam.ExecRuntimeSnapshot{}, err
	}
	entry, err := c.ensure(ctx, snapshot)
	if err != nil {
		return seam.ExecRuntimeSnapshot{}, err
	}
	return cloneExecRuntimeSnapshot(entry.state), nil
}

func (c *execRuntimeCache) cached(revision uint64) (execRuntimeEntry, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	entry, ok := c.byRev[revision]
	return entry, ok
}

func (c *execRuntimeCache) ensure(ctx context.Context, snapshot config.Snapshot) (execRuntimeEntry, error) {
	if snapshot.Revision == 0 {
		return execRuntimeEntry{}, fmt.Errorf("configuration revision is unavailable")
	}
	if entry, ok := c.cached(snapshot.Revision); ok {
		return entry, nil
	}
	c.build.Lock()
	defer c.build.Unlock()
	if entry, ok := c.cached(snapshot.Revision); ok {
		return entry, nil
	}
	desired := snapshot.Config.Tools.ExecRuntimes
	overrides := make(map[toolsexec.ID]string, len(desired))
	for id, path := range desired {
		overrides[toolsexec.ID(id)] = path
	}
	table, err := toolsexec.ResolveAll(toolsexec.Config{Overrides: overrides}, c.log)
	if err != nil {
		return execRuntimeEntry{}, err
	}
	observedAt := time.Now().UTC()
	state := seam.ExecRuntimeSnapshot{ConfigRevision: snapshot.Revision, ObservedAt: observedAt, Runtimes: table.Observations()}
	for _, runtime := range state.Runtimes {
		c.log.Info("exec runtime revision observed", "module", string(seam.ModuleTools), "receipt", true,
			"config_revision", snapshot.Revision, "runtime", runtime.RuntimeID, "state", runtime.State,
			"executable", runtime.Executable, "source", runtime.Source, "cause", runtime.Cause)
	}
	entry := execRuntimeEntry{table: table, state: state}
	c.mu.Lock()
	c.byRev[snapshot.Revision] = entry
	c.mu.Unlock()
	return entry, nil
}

func cloneExecRuntimeSnapshot(state seam.ExecRuntimeSnapshot) seam.ExecRuntimeSnapshot {
	state.Runtimes = append([]seam.ExecRuntimeObservation(nil), state.Runtimes...)
	return state
}
