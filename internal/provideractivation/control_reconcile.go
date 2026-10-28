package provideractivation

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Reconcile resolves only this coordinator's exact pending settings activation.
// It never retries a commit or a provider effect. A revision or receipt mismatch
// keeps admissions held instead of choosing an apparently newer configuration.
func (a *Authority) Reconcile(ctx context.Context) (seam.ConfigApplyReceipt, error) {
	if err := a.take(ctx); err != nil {
		return seam.ConfigApplyReceipt{}, err
	}
	defer a.release()
	if a.pending == nil {
		return seam.ConfigApplyReceipt{}, failure("no_pending_activation")
	}
	return a.reconcileControl(ctx)
}
func (a *Authority) reconcileControl(ctx context.Context) (seam.ConfigApplyReceipt, error) {
	p := a.pending
	saved, receipt, found, err := a.config.ObservePreparedControl(ctx, p.prepared)
	if err != nil {
		return receipt, err
	}
	switch saved.Revision {
	case p.expected:
	case p.next.Revision:
	default:
		return receipt, failure("activation_revision_unrelated")
	}
	state, err := a.runtime.Reconcile(ctx, saved.Revision)
	if err != nil || state == providerruntime.Unknown {
		return receipt, err
	}
	a.pending = nil
	a.log.Info("provider settings uncertainty reconciled", "module", "config", "component", "provider-activation", "revision", saved.Revision, "outcome", string(state))
	if found {
		return a.config.ObserveControlCommit(ctx, receipt)
	}
	return seam.ConfigApplyReceipt{}, nil
}
