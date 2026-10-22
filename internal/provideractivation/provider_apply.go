package provideractivation

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
)

// ApplyProviders prepares external capabilities before the publication gate,
// then commits config, credential state and handoff together. Its receipt is
// provisional on error; an unknown commit must be reconciled before retrying.
func (a *Authority) ApplyProviders(ctx context.Context, input ProviderCommand) (config.ProviderCommandReceipt, error) {
	return a.applyProviders(ctx, input, false, false)
}

// BootstrapProviders creates fresh resource generations for a new empty runtime.
// Durable config revision N and empty runtime revision 0 are distinct fences.
// Each unavailable route is published with its cause alongside healthy routes.
func (a *Authority) BootstrapProviders(ctx context.Context, input ProviderCommand) (config.ProviderCommandReceipt, error) {
	return a.applyProviders(ctx, input, true, true)
}

// RecoverProviders publishes automatic source recovery against the current
// runtime revision. Unavailable routes do not roll back healthy enrollment;
// user ApplyProviders mutations retain their transactional target semantics.
func (a *Authority) RecoverProviders(ctx context.Context, input ProviderCommand) (config.ProviderCommandReceipt, error) {
	return a.applyProviders(ctx, input, false, true)
}

func (a *Authority) applyProviders(ctx context.Context, input ProviderCommand, bootstrap, automatic bool) (config.ProviderCommandReceipt, error) {
	if err := a.take(ctx); err != nil {
		return config.ProviderCommandReceipt{}, err
	}
	defer a.release()
	return a.applyProvidersHeld(ctx, input, bootstrap, automatic)
}

// applyProvidersHeld runs a provider activation while the caller already owns
// the authority gate. Config file provider changes use it to join their public
// settings action to the same provider publication transaction.
func (a *Authority) applyProvidersHeld(ctx context.Context, input ProviderCommand, bootstrap, automatic bool) (config.ProviderCommandReceipt, error) {
	if a.providers == nil {
		return config.ProviderCommandReceipt{}, failure("providers_not_installed")
	}
	if a.pending != nil {
		if _, err := a.reconcileControl(ctx); err != nil {
			return config.ProviderCommandReceipt{}, err
		}
	}
	if a.pendingProvider != nil {
		if _, err := a.reconcileProvider(ctx); err != nil {
			return config.ProviderCommandReceipt{}, err
		}
	}
	cmd, err := copyProviderCommand(input)
	if err != nil {
		return config.ProviderCommandReceipt{}, err
	}
	saved, found, err := a.config.LookupProviderCommand(ctx, cmd.Config)
	if err != nil {
		return saved, err
	}
	if found {
		return a.observeProviderReplay(ctx, saved, bootstrap)
	}
	live := a.runtime.Diagnostics()
	expectedRuntime := cmd.Config.ExpectedRevision
	if bootstrap {
		expectedRuntime = 0
	}
	if live.Closed || live.Held || live.ActiveRevision != expectedRuntime {
		a.log.Warn("provider runtime is not aligned for publication", "module", "config",
			"component", "provider-activation", "command_id", cmd.Config.CommandID,
			"expected_runtime_revision", expectedRuntime, "active_runtime_revision", live.ActiveRevision,
			"runtime_closed", live.Closed, "runtime_held", live.Held,
			"cause", "provider_runtime_not_ready")
		return config.ProviderCommandReceipt{}, failure("provider_runtime_not_ready")
	}
	p, err := a.prepareProvider(ctx, cmd, bootstrap, automatic)
	if err != nil {
		a.logProviderFailure("prepare", cmd.Config, "", err)
		return config.ProviderCommandReceipt{}, err
	}
	if p.prepared.Replayed() {
		return a.observeProviderReplay(ctx, p.prepared.Receipt(), bootstrap)
	}
	p.runtimeExpected = p.prior.Revision
	p.bootstrap = bootstrap
	if bootstrap {
		p.runtimeExpected = 0
	}
	var receipt config.ProviderCommandReceipt
	entered := false
	state, activationErr := a.runtime.Activate(ctx, p.runtimeExpected, p.candidate, func(commitCtx context.Context, proposal providerruntime.ActivationProposal) (providerruntime.CommitState, error) {
		entered = true
		var commitState providerruntime.CommitState
		receipt, commitState, err = a.commitProvider(commitCtx, p, proposal)
		return commitState, err
	})
	if state == providerruntime.Unknown && entered {
		p.credentialBatch.MarkCommitUnknown()
		a.pendingProvider = &pendingProvider{preparation: p, receipt: receipt}
		a.log.Error("provider replacement commit uncertain", "module", "config", "component", "provider-activation", "command_id", cmd.Config.CommandID, "attempt_id", p.attempt, "prior_revision", p.prior.Revision, "proposed_revision", p.next.Revision)
		return receipt, activationErr
	}
	if state != providerruntime.Committed {
		a.logProviderFailure("publication", cmd.Config, p.attempt, activationErr)
		_ = a.runtime.Abort(context.Background(), p.candidate)
		discardProviderCredentials(p)
		return receipt, activationErr
	}
	if err = p.credentialBatch.MarkCommitted(); err != nil {
		return receipt, err
	}
	if err = a.config.ObserveProviderCommit(ctx, receipt); err != nil {
		return receipt, err
	}
	a.log.Info("provider command applied", "module", "config", "component", "provider-activation",
		"command_id", cmd.Config.CommandID, "attempt_id", p.attempt,
		"receipt_id", receipt.ReceiptID, "prior_revision", receipt.PriorRevision,
		"resulting_revision", receipt.ResultingRevision,
		"routes_published", len(p.candidate.Snapshot().Routes), "routes_unavailable", len(p.command.Excluded))
	return receipt, nil
}

func (a *Authority) commitProvider(ctx context.Context, p *providerPreparation, proposal providerruntime.ActivationProposal) (config.ProviderCommandReceipt, providerruntime.CommitState, error) {
	empty := config.ProviderCommandReceipt{}
	if proposal.ExpectedRevision != p.runtimeExpected || proposal.NewRevision != p.next.Revision {
		return empty, providerruntime.NotCommitted, failure("provider_proposal_mismatch")
	}
	handoff, err := providerHandoff(p, proposal)
	if err != nil {
		return empty, providerruntime.NotCommitted, err
	}
	p.handoff = handoff
	tx, err := a.ledger.BeginWrite(ctx)
	if err != nil {
		return empty, providerruntime.NotCommitted, err
	}
	defer tx.Rollback()
	if p.reservation != nil {
		if err = a.providers.Generations.CheckReservationTx(ctx, tx, *p.reservation); err != nil {
			return empty, providerruntime.NotCommitted, err
		}
	}
	receipt, err := a.config.ApplyPreparedProviderCommandTx(ctx, tx, p.prepared, handoff)
	if err != nil {
		return receipt, providerruntime.NotCommitted, err
	}
	if receipt.AttemptID != p.attempt || receipt.PriorRevision != p.prior.Revision || receipt.ResultingRevision != p.next.Revision || receipt.Outcome != "applied" {
		return receipt, providerruntime.NotCommitted, failure("provider_receipt_candidate_mismatch")
	}
	if _, err = a.providers.Credentials.ApplyPreparedBatchTx(ctx, tx, p.credentialBatch); err != nil {
		return receipt, providerruntime.NotCommitted, err
	}
	if err = a.checkProviderGrants(ctx, tx, p); err != nil {
		return receipt, providerruntime.NotCommitted, err
	}
	if err = tx.Commit(); err != nil {
		return receipt, providerruntime.Unknown, failure("provider_commit_unknown")
	}
	return receipt, providerruntime.Committed, nil
}

func (a *Authority) observeProviderReplay(ctx context.Context, saved config.ProviderCommandReceipt, bootstrap bool) (config.ProviderCommandReceipt, error) {
	if bootstrap {
		live := a.runtime.Diagnostics()
		durable, err := a.config.Read(ctx)
		if err != nil {
			return saved, err
		}
		if live.Closed || live.Held || live.ActiveRevision != saved.ResultingRevision || durable.Revision != saved.ResultingRevision {
			return saved, failure("bootstrap_replay_requires_new_command")
		}
	}
	// This only retries durable readback and consumer observation. It never
	// reserves a generation, observes credentials or reconstructs a resource.
	if err := a.config.ObserveProviderCommit(ctx, saved); err != nil {
		return saved, err
	}
	return saved, nil
}
