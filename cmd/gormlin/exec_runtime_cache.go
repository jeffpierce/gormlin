package main

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
	toolsexec "github.com/jeffpierce/gormlin/internal/tools/exec"
)

// execRuntimeCache stores observations by config revision and reuses discovery
// across consecutive revisions with identical runtime overrides.
type execRuntimeCache struct {
	config *config.Authority
	log    *slog.Logger
	mu     sync.RWMutex
	build  sync.Mutex
	byRev  map[uint64]execRuntimeEntry

	latestRevision uint64            // guarded by build
	latestDesired  map[string]string // guarded by build
}

type execRuntimeEntry struct {
	table             toolsexec.Table
	state             seam.ExecRuntimeSnapshot
	discoveryRevision uint64
}

func newExecRuntimeCache(authority *config.Authority, log *slog.Logger) *execRuntimeCache {
	if log == nil {
		log = slog.Default()
	}
	return &execRuntimeCache{config: authority, log: log, byRev: make(map[uint64]execRuntimeEntry)}
}

// prime starts discovery for this revision in the background and returns at once:
// probing the shells takes about 0.7 s and chat does not need it. The first exec call
// (resolve) or Admin runtime read (readState) that needs the table waits for it and
// logs how long. It runs from the boot composition and from the configuration
// consumer dispatcher, which must not be held for the probe either.
func (c *execRuntimeCache) prime(snapshot config.Snapshot) error {
	if snapshot.Revision == 0 {
		return fmt.Errorf("configuration revision is unavailable")
	}
	if _, ok := c.cached(snapshot.Revision); ok {
		return nil
	}
	go func() {
		if c.config != nil {
			if live := c.config.Current().Revision; snapshot.Revision < live {
				c.log.Debug("exec runtime discovery skipped: a newer revision is live", "module", string(seam.ModuleTools),
					"config_revision", snapshot.Revision, "live_revision", live)
				return
			}
		}
		if _, err := c.ensure(context.Background(), snapshot); err != nil {
			c.log.Error("exec runtime discovery failed", "module", string(seam.ModuleTools), "receipt", true,
				"config_revision", snapshot.Revision, "cause", err.Error(), "effect", "the next exec call or Admin runtime read retries discovery")
		}
	}()
	return nil
}

// await is ensure for a caller that needs the table now. If discovery for the
// revision has not finished it waits, stops waiting when ctx ends, and logs the
// wait (wait_ms) with who waited.
func (c *execRuntimeCache) await(ctx context.Context, snapshot config.Snapshot, caller string) (execRuntimeEntry, error) {
	if entry, ok := c.cached(snapshot.Revision); ok {
		return entry, nil
	}
	type outcome struct {
		entry execRuntimeEntry
		err   error
	}
	start, done := time.Now(), make(chan outcome, 1)
	go func() {
		entry, err := c.ensure(ctx, snapshot)
		done <- outcome{entry, err}
	}()
	var out outcome
	select {
	case out = <-done:
	case <-ctx.Done():
		out.err = ctx.Err()
	}
	if waited := time.Since(start); waited >= time.Millisecond {
		c.log.InfoContext(ctx, "exec runtime table waited for discovery", "module", string(seam.ModuleTools), "receipt", true,
			"caller", caller, "config_revision", snapshot.Revision, "wait_ms", waited.Milliseconds(), "ok", out.err == nil)
	}
	return out.entry, out.err
}

// resolve returns the table for the live configuration. Exec never pins a
// revision: shipped runtimes need no operator action and overrides come from
// the live gormlin.json values. The first call after boot waits for discovery.
func (c *execRuntimeCache) resolve(ctx context.Context) (toolsexec.Table, error) {
	if c.config == nil {
		return toolsexec.Table{}, fmt.Errorf("configuration reader is unavailable")
	}
	entry, err := c.await(ctx, c.config.Current(), "exec")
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
	// Admin reads the runtime table of the live settings; a save between the
	// view's config read and this one is logged, not an error.
	snapshot, err := c.config.ReadCurrent(ctx, revision, "exec_runtime_state")
	if err != nil {
		return seam.ExecRuntimeSnapshot{}, err
	}
	entry, err := c.await(ctx, snapshot, "config_read")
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
	if snapshot.Revision > c.latestRevision && c.latestRevision != 0 && maps.Equal(desired, c.latestDesired) {
		entry, _ := c.cached(c.latestRevision)
		entry.state.ConfigRevision = snapshot.Revision
		c.remember(snapshot, entry)
		c.log.InfoContext(ctx, "exec runtime discovery reused", "module", string(seam.ModuleTools), "receipt", true,
			"config_revision", snapshot.Revision, "discovery_revision", entry.discoveryRevision)
		return entry, nil
	}

	start, span := time.Now(), beginBootSpan("exec-runtime-discovery")
	overrides := make(map[toolsexec.ID]string, len(desired))
	for id, path := range desired {
		overrides[toolsexec.ID(id)] = path
	}
	table, err := toolsexec.ResolveAll(toolsexec.Config{Overrides: overrides}, c.log)
	if err != nil {
		span.end(c.log, err)
		return execRuntimeEntry{}, err
	}
	observedAt := time.Now().UTC()
	state := seam.ExecRuntimeSnapshot{ConfigRevision: snapshot.Revision, ObservedAt: observedAt, Runtimes: table.Observations()}
	for _, runtime := range state.Runtimes {
		c.log.Info("exec runtime revision observed", "module", string(seam.ModuleTools), "receipt", true,
			"config_revision", snapshot.Revision, "runtime", runtime.RuntimeID, "state", runtime.State,
			"executable", runtime.Executable, "source", runtime.Source, "cause", runtime.Cause)
	}
	entry := execRuntimeEntry{table: table, state: state, discoveryRevision: snapshot.Revision}
	c.remember(snapshot, entry)
	c.log.InfoContext(ctx, "exec runtime discovery complete", "module", string(seam.ModuleTools), "receipt", true,
		"config_revision", snapshot.Revision, "elapsed_ms", time.Since(start).Milliseconds())
	span.end(c.log, nil)
	return entry, nil
}

// remember is called with build held. An older read cannot displace the
// latest inputs used for discovery reuse.
func (c *execRuntimeCache) remember(snapshot config.Snapshot, entry execRuntimeEntry) {
	if snapshot.Revision > c.latestRevision {
		c.latestRevision = snapshot.Revision
		c.latestDesired = maps.Clone(snapshot.Config.Tools.ExecRuntimes)
	}
	c.mu.Lock()
	c.byRev[snapshot.Revision] = entry
	c.mu.Unlock()
}

func cloneExecRuntimeSnapshot(state seam.ExecRuntimeSnapshot) seam.ExecRuntimeSnapshot {
	state.Runtimes = append([]seam.ExecRuntimeObservation(nil), state.Runtimes...)
	return state
}
