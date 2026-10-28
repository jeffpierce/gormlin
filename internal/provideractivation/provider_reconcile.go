package provideractivation

import (
	"bytes"
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
)

// ReconcileProviders reads the exact command and complete configuration in one
// read transaction. It never reruns source observation, resource creation or a
// commit, and cannot adopt another coordinator's pending runtime publication.
func (a *Authority) ReconcileProviders(ctx context.Context) (config.ProviderCommandReceipt, error) {
	if err := a.take(ctx); err != nil {
		return config.ProviderCommandReceipt{}, err
	}
	defer a.release()
	if a.pendingProvider == nil {
		return config.ProviderCommandReceipt{}, failure("no_pending_provider_activation")
	}
	return a.reconcileProvider(ctx)
}
func (a *Authority) reconcileProvider(ctx context.Context) (config.ProviderCommandReceipt, error) {
	pending := a.pendingProvider
	p := pending.preparation
	saved, receipt, _, err := a.config.ObservePreparedProviderCommandTx(ctx, p.prepared)
	if err != nil {
		return receipt, err
	}
	runtimeRevision := saved.Revision
	switch saved.Revision {
	case p.prior.Revision:
		runtimeRevision = p.runtimeExpected
	case p.next.Revision:
	default:
		return receipt, failure("provider_reconcile_revision_unrelated")
	}
	proposed := saved.Revision == p.next.Revision
	if err = a.providers.Credentials.CheckPreparedBatchRead(ctx, p.credentialBatch, proposed); err != nil {
		return receipt, err
	}
	state, err := a.runtime.Reconcile(ctx, runtimeRevision)
	if err != nil || state == providerruntime.Unknown {
		return receipt, err
	}
	if (state == providerruntime.Committed) != proposed {
		return receipt, failure("provider_reconcile_runtime_side_mismatch")
	}
	if proposed {
		if err = p.credentialBatch.MarkCommitted(); err != nil {
			return receipt, err
		}
	}
	a.pendingProvider = nil
	a.log.Info("provider replacement uncertainty reconciled", "module", "config", "component", "provider-activation", "command_id", p.command.Config.CommandID, "attempt_id", p.attempt, "revision", saved.Revision, "outcome", string(state))
	if state == providerruntime.NotCommitted {
		discardProviderCredentials(p)
		return config.ProviderCommandReceipt{}, nil
	}
	if err = a.config.ObserveProviderCommit(ctx, receipt); err != nil {
		return receipt, err
	}
	if p.command.control != nil {
		if _, err = a.config.ObserveControlCommit(ctx, p.command.control.Receipt()); err != nil {
			return receipt, err
		}
	}
	return receipt, nil
}
func sameProviderJSON(left, right any) bool {
	a, err := json.Marshal(left)
	if err != nil {
		return false
	}
	b, err := json.Marshal(right)
	return err == nil && bytes.Equal(a, b)
}
