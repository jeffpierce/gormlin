package mcpclient

import (
	"context"
	"errors"
	"time"
)

// A stdio server started through uvx or npx can need longer than the 15 s handshake (open_runtime.go) on a busy
// boot: the package manager resolves and unpacks before the server speaks. Such a server then stayed failed until
// someone pressed Reconnect. A server whose FIRST connect (generation 1 of its entry) timed out gets one automatic
// retry timeoutRetryDelay later, when boot has settled. One only: the retry is generation 2, so its own failure is
// final, and Admin Reconnect stays the manual path. Anything that moved the entry meanwhile (Reconnect, Enable,
// Disable, a config change, removal, Close) supersedes the retry, which is then skipped with its reason.

// timeoutRetryDelay is how long after a first-connect timeout the one retry runs.
var timeoutRetryDelay = 60 * time.Second

// timeoutRetryCandidate reports whether a failed preparation earns the one retry.
func timeoutRetryCandidate(p *preparation, cause string) bool {
	return cause == "timed_out" && p.generation == 1
}

// scheduleTimeoutRetry runs the one retry for p's entry after timeoutRetryDelay. Called after p's failure was
// recorded as the entry's current state; intent is that entry's intent then.
func (m *Manager) scheduleTimeoutRetry(p *preparation, intent uint64) {
	name, delay := p.config.Name, timeoutRetryDelay
	m.log.Info("mcp client retry after boot timeout", "module", "mcp.client", "server", name, "attempt", 1,
		"outcome", "scheduled", "first_operation_id", p.operationID, "first_generation", p.generation,
		"config_revision", p.revision, "delay_ms", delay.Milliseconds())
	go func() {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-m.ctx.Done():
			m.log.Info("mcp client retry after boot timeout", "module", "mcp.client", "server", name, "attempt", 1,
				"outcome", "skipped", "reason", "manager_closed")
			return
		case <-timer.C:
		}
		m.runTimeoutRetry(p.entry, name, intent)
	}()
}

func (m *Manager) runTimeoutRetry(entry *serverEntry, name string, intent uint64) {
	m.mu.Lock()
	reason := ""
	switch {
	case m.closed:
		reason = "manager_closed"
	case m.servers[name] != entry:
		reason = "server_removed"
	case entry.intent != intent:
		reason = "superseded_by_reconnect_enable_disable_or_config_change"
	case !entry.config.Enabled || entry.runtimeDisabled:
		reason = "disabled"
	case entry.state != "failed":
		reason = "state_" + entry.state
	}
	if reason != "" {
		m.mu.Unlock()
		m.log.Info("mcp client retry after boot timeout", "module", "mcp.client", "server", name, "attempt", 1,
			"outcome", "skipped", "reason", reason)
		return
	}
	prep := m.beginPreparationLocked(m.ctx, entry, cloneConfig(entry.config), entry.revision)
	m.mu.Unlock()
	m.statusMoved(name, "timeout_retry_connecting")
	started := time.Now()
	state, err := m.runPreparation(prep)
	attrs := []any{"module", "mcp.client", "server", name, "attempt", 1, "operation_id", prep.operationID,
		"generation", prep.generation, "config_revision", prep.revision, "duration_ms", time.Since(started).Milliseconds()}
	if errors.Is(err, errPreparationSuperseded) || errors.Is(err, context.Canceled) {
		m.log.Info("mcp client retry after boot timeout", append(attrs, "outcome", "superseded", "cause", safeCause(err))...)
		return
	}
	if err != nil {
		m.log.Info("mcp client retry after boot timeout", append(attrs, "outcome", "failed", "state", state.State,
			"cause", safeCause(err), "effect", "no further automatic retry; Admin > MCP servers > Reconnect")...)
		return
	}
	m.log.Info("mcp client retry after boot timeout", append(attrs, "outcome", "connected", "catalog_count", state.CatalogCount)...)
}
