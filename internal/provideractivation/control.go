package provideractivation

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
	"reflect"
)

// ApplyConfig preserves ConfigAuthority command/digest semantics while carrying
// the same provider resources into the new settings revision. The runtime gate
// spans only the short ledger commit and publication, never source observation.
func (a *Authority) ApplyConfig(ctx context.Context, cmd seam.ConfigApplyCommand) (seam.ConfigApplyReceipt, error) {
	if err := a.take(ctx); err != nil {
		return seam.ConfigApplyReceipt{}, err
	}
	defer a.release()
	if a.pendingProvider != nil {
		if _, err := a.reconcileProvider(ctx); err != nil {
			return seam.ConfigApplyReceipt{}, err
		}
	}
	if a.pending != nil {
		if _, err := a.reconcileControl(ctx); err != nil {
			return seam.ConfigApplyReceipt{}, err
		}
	}
	prepared, resolved, err := a.config.PrepareCurrentControlChange(ctx, cmd)
	if err != nil {
		return seam.ConfigApplyReceipt{}, err
	}
	if resolved.ExpectedRevision != cmd.ExpectedRevision {
		a.log.Info("configuration action rebased on current settings", "module", "config", "command_id", cmd.CommandID,
			"submitted_revision", cmd.ExpectedRevision, "current_revision", resolved.ExpectedRevision)
	}
	cmd = resolved
	next, changes := prepared.Snapshot()
	if !changes {
		return a.commitReceiptOnly(ctx, prepared)
	}
	prior, err := a.config.Read(ctx)
	if err != nil {
		return seam.ConfigApplyReceipt{}, err
	}
	if providerConfigChanged(prior.Config, next.Config) {
		return a.applyProviderConfig(ctx, prepared, cmd, next)
	}
	candidate, err := a.runtime.PrepareRevision(ctx, cmd.ExpectedRevision, next.Revision)
	if err != nil {
		return seam.ConfigApplyReceipt{}, err
	}
	var receipt seam.ConfigApplyReceipt
	commitEntered := false
	state, activationErr := a.runtime.Activate(ctx, cmd.ExpectedRevision, candidate, func(ctx context.Context, proposal providerruntime.ActivationProposal) (providerruntime.CommitState, error) {
		commitEntered = true
		tx, err := a.ledger.BeginWrite(ctx)
		if err != nil {
			return providerruntime.NotCommitted, err
		}
		defer tx.Rollback()
		receipt, err = a.config.ApplyPreparedControlTx(ctx, tx, prepared)
		if err != nil {
			return providerruntime.NotCommitted, err
		}
		if receipt.Outcome == "applied" && (receipt.ResultingRevision == nil || *receipt.ResultingRevision != proposal.NewRevision || receipt.ObservedRevision != proposal.ExpectedRevision) {
			return providerruntime.NotCommitted, failure("control_result_mismatch")
		}
		if err = tx.Commit(); err != nil {
			return providerruntime.Unknown, failure("control_commit_unknown")
		}
		if receipt.Outcome != "applied" {
			return providerruntime.NotCommitted, nil
		}
		return providerruntime.Committed, nil
	})
	if state == providerruntime.Unknown && !commitEntered {
		_ = a.runtime.Abort(context.Background(), candidate)
		return receipt, activationErr
	}
	if state == providerruntime.Unknown {
		a.pending = &pendingControl{prepared: prepared, expected: cmd.ExpectedRevision, next: next}
		a.log.Error("provider settings commit uncertain", "module", "config", "component", "provider-activation", "command_id", cmd.CommandID, "expected_revision", cmd.ExpectedRevision, "proposed_revision", next.Revision)
		return receipt, activationErr
	}
	if state != providerruntime.Committed {
		_ = a.runtime.Abort(context.Background(), candidate)
		if receipt.Outcome == "rejected" {
			return a.config.ObserveControlCommit(ctx, receipt)
		}
		return receipt, activationErr
	}
	return a.config.ObserveControlCommit(ctx, receipt)
}

func providerConfigChanged(prior, next config.Config) bool {
	return !reflect.DeepEqual(prior.Providers, next.Providers) || prior.ProviderOrigin != next.ProviderOrigin
}

func (a *Authority) applyProviderConfig(ctx context.Context, prepared *config.PreparedControlChange, cmd seam.ConfigApplyCommand, next config.Snapshot) (seam.ConfigApplyReceipt, error) {
	if a.providers == nil || a.providers.PlanConfig == nil {
		return seam.ConfigApplyReceipt{}, failure("provider_plan_unavailable")
	}
	planSnapshot := next
	planSnapshot.Revision = cmd.ExpectedRevision
	plan, err := a.providers.PlanConfig(ctx, planSnapshot, cmd)
	if err != nil {
		return seam.ConfigApplyReceipt{}, err
	}
	if plan.Config.CommandID != cmd.CommandID || plan.Config.ExpectedRevision != cmd.ExpectedRevision || plan.Config.Source != cmd.Source || !reflect.DeepEqual(plan.Config.Endpoint, cmd.Endpoint) || next.Config.Providers == nil || !reflect.DeepEqual(plan.Config.Desired, next.Config.Providers.Desired) {
		return seam.ConfigApplyReceipt{}, failure("provider_plan_mismatch")
	}
	plan.control = prepared
	// Watched-file provider edits are desired configuration, not an explicit
	// request to make every changed route immediately usable. Publish valid
	// desired state while isolating unavailable routes with their live cause.
	if _, err := a.applyProvidersHeld(ctx, plan, false, true); err != nil {
		return prepared.Receipt(), err
	}
	return a.config.ObserveControlCommit(ctx, prepared.Receipt())
}

func (a *Authority) commitReceiptOnly(ctx context.Context, p *config.PreparedControlChange) (seam.ConfigApplyReceipt, error) {
	tx, err := a.ledger.BeginWrite(ctx)
	if err != nil {
		return seam.ConfigApplyReceipt{}, err
	}
	defer tx.Rollback()
	receipt, err := a.config.ApplyPreparedControlTx(ctx, tx, p)
	if err != nil {
		return receipt, err
	}
	if receipt.Outcome == "applied" && !p.Replayed() {
		return receipt, failure("unexpected_control_publication")
	}
	if err = tx.Commit(); err != nil {
		return receipt, failure("control_receipt_commit_unknown")
	}
	return a.config.ObserveControlCommit(ctx, receipt)
}
