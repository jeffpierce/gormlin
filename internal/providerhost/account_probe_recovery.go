package providerhost

import (
	"context"
	"time"
)

// One worker owns the actual settlement, not a replay of the account command.
// It ends at settlement or resource shutdown. Each attempt is time bounded;
// persistent failures back off to one read/reconcile attempt every 30 seconds.
func (a *AccountAdmin) startProbeRecovery(recovery *accountKeyRecovery) {
	ctx, finish, err := a.resources.beginPreparation(context.Background())
	if err != nil {
		recovery.plan.probe.SaveCause = "probe_recovery_host_stopping"
		return
	}
	go func() {
		defer finish()
		delay := 250 * time.Millisecond
		for {
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			attemptCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			select {
			case a.gate <- struct{}{}:
			case <-attemptCtx.Done():
				cancel()
				if ctx.Err() != nil {
					return
				}
				delay = probeRecoveryBackoff(delay)
				continue
			}
			if a.keyRecovery != recovery {
				<-a.gate
				cancel()
				return
			}
			err := a.recoverAccountKey(attemptCtx)
			settled := a.keyRecovery != recovery
			if err != nil {
				recovery.plan.probe.SaveCause = boundedCause(err)
				a.retainProbeOutcome(recovery.plan.probe)
				a.log.Warn("probe publication reconciliation retry", "module", "providerhost", "command_id", recovery.request.CommandID,
					"account_id", recovery.request.AccountID, "cause", boundedCause(err), "retry_after_ms", probeRecoveryBackoff(delay).Milliseconds())
			}
			<-a.gate
			cancel()
			if settled {
				return
			}
			delay = probeRecoveryBackoff(delay)
		}
	}()
}

func probeRecoveryBackoff(delay time.Duration) time.Duration {
	delay *= 2
	if delay > 30*time.Second {
		return 30 * time.Second
	}
	return delay
}
