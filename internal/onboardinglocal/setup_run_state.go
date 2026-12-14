package onboardinglocal

import (
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// daemonWaitWarnAfter is the failed poll of a daemon that does not answer
// (one a second) that writes the one WARN while the wait goes on.
const daemonWaitWarnAfter = 30

// waitForDaemon polls the daemon every second until it answers, the managed
// process ends or the operation stops. Each poll is a try (diag.WithRetry):
// a refused connection while the daemon starts is INFO, not ERROR. A failed
// poll that is polled again is one INFO line with will_retry and its failure:
// its own error (such as a reply that does not decode after HTTP 200) and the
// last unit that failed under it. The first poll's failure and the last one's
// are named on the WARN that ends the wait when the managed process has ended
// (daemon_start_failed, the only line for that poll), on the one WARN after
// daemonWaitWarnAfter failed polls, and on the INFO written at every level
// when the daemon answers after failed polls.
func (m *Manager) waitForDaemon(op *operation, managedServe bool) bool {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	var first, last slog.Attr
	failed := 0
	for {
		if op.ctx.Err() != nil {
			m.interrupted(op)
			return false
		}
		revision, endpoint, model, err := m.embeddingConfig(op.ctx)
		if err != nil {
			if op.ctx.Err() != nil {
				m.interrupted(op)
			} else {
				m.fail(op, typedCause(err, "config_unavailable"))
			}
			return false
		}
		if !setupConsentMatches(op.consent, revision, endpoint, model) {
			m.fail(op, "setup_changed")
			return false
		}
		m.updateTarget(op, revision, endpoint, model)
		tryCtx, try := diag.WithRetry(op.ctx)
		_, err = m.tagsAt(tryCtx, endpoint)
		try.Done()
		if err == nil {
			if failed > 0 {
				diag.LogDurable(m.log, "onboarding local daemon answered", "operation_id", op.id, "receipt", true,
					"failed_polls", failed, first, last)
			}
			return true
		}
		failed++
		failure := diag.Failure("failure", try, err)
		last = failure
		last.Key = "last_failure"
		if failed == 1 {
			first = failure
			first.Key = "first_failure"
		}
		if managedServe {
			m.mu.Lock()
			processEnded := op.process == nil
			m.mu.Unlock()
			if processEnded {
				m.fail(op, "daemon_start_failed", "failed_polls", failed, first, last)
				return false
			}
		}
		if failed == daemonWaitWarnAfter {
			m.log.Warn("onboarding local daemon not answering", "operation_id", op.id, "failed_polls", failed,
				first, last, diag.KeyWillRetry, true, "effect", "setup waits for the Ollama server; it is polled every second until it answers or setup stops")
		} else {
			m.log.Info("onboarding local daemon poll failed", "operation_id", op.id, "failed_polls", failed,
				failure, diag.KeyWillRetry, true)
		}
		select {
		case <-op.ctx.Done():
			m.interrupted(op)
			return false
		case <-ticker.C:
		}
	}
}

func (m *Manager) setStage(op *operation, stage string, revision uint64, endpoint, model string) {
	m.mu.Lock()
	op.stage, op.revision, op.endpoint, op.model, op.pullModel = stage, revision, endpoint, model, model
	op.view.Stage, op.view.ConfigRevision, op.view.Endpoint, op.view.Model, op.view.ObservedAt = stage, revision, endpoint, model, now()
	m.bumpSetupProjection()
	m.mu.Unlock()
	m.changedOperation(op)
	_ = m.persistSetup(op)
}

func (m *Manager) updateTarget(op *operation, revision uint64, endpoint, model string) {
	m.mu.Lock()
	op.revision, op.endpoint, op.model, op.pullModel = revision, endpoint, model, model
	op.view.ConfigRevision, op.view.Endpoint, op.view.Model, op.view.ObservedAt = revision, endpoint, model, now()
	m.bumpSetupProjection()
	m.mu.Unlock()
	m.changedOperation(op)
	_ = m.persistSetup(op)
}

func (m *Manager) finishSetup(op *operation, status, cause, digest string) {
	m.mu.Lock()
	if op.cancelRequested || op.ctx.Err() != nil {
		status, cause, digest = "cancelled", "cancel_requested", ""
		if m.ctx.Err() != nil {
			cause = "host_shutdown"
		}
	}
	if op.view.Cause == "process_cleanup_unconfirmed" || op.setupPersistError {
		if status == "failed" {
			op.cleanupPreviousCause = cause
		}
		cause = op.view.Cause
	}
	op.view.Status, op.view.Cause, op.view.Digest, op.view.ObservedAt = seam.LocalModelOperationStatus(status), cause, digest, now()
	m.bumpSetupProjection()
	m.mu.Unlock()
	m.changedOperation(op)
	_ = m.persistSetup(op)
	m.log.Info("Ollama embedding setup completed", "operation_id", op.id, "status", status, "cause", cause, "config_revision", op.revision)
}
