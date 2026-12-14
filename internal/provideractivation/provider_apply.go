package provideractivation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
)

// ApplyProviders prepares external capabilities before the publication gate,
// then commits config, credential state and handoff together. Its receipt is
// provisional on error; an unknown commit must be reconciled before retrying.
// A command with a delta is re-applied to the live settings when they moved
// (provider_delta.go).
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
// user ApplyProviders mutations are all-or-nothing across their targets.
func (a *Authority) RecoverProviders(ctx context.Context, input ProviderCommand) (config.ProviderCommandReceipt, error) {
	return a.applyProviders(ctx, input, false, true)
}

// applyProvidersHeld runs a provider activation while the caller already owns
// the authority gate. Config file provider changes use it to join their public
// settings action to the same provider publication.
func (a *Authority) applyProvidersHeld(ctx context.Context, input ProviderCommand, bootstrap, automatic bool) (config.ProviderCommandReceipt, error) {
	if a.providers == nil {
		return config.ProviderCommandReceipt{}, failure("providers_not_installed")
	}
	var try *diag.RetryScope
	if automatic {
		// An automatic activation is one try (diag.WithRetry): its owner (startup,
		// legacy adoption, the late login environment) runs a failed one again,
		// and route recovery retries each route it publishes unavailable.
		ctx, try = diag.WithRetry(ctx)
		defer try.Done()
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
			"cause", "provider_runtime_not_ready", "effect", "provider command refused")
		return config.ProviderCommandReceipt{}, failure("provider_runtime_not_ready")
	}
	p, err := a.prepareProvider(ctx, cmd, bootstrap, automatic)
	if err != nil {
		a.logProviderFailure(ctx, "prepare", cmd, "", err)
		return config.ProviderCommandReceipt{}, err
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
	if state == providerruntime.CommitPending && entered {
		p.credentialBatch.MarkCommitPending()
		if p.command.material != nil {
			p.command.material.MarkPending()
		}
		a.pendingProvider = &pendingProvider{preparation: p}
		a.log.Error("provider replacement commit uncertain", "module", "config", "component", "provider-activation", "command_id", cmd.Config.CommandID, "attempt_id", p.attempt, "prior_revision", p.prior.Revision, "proposed_revision", p.next.Revision)
		return receipt, &pendingProviderError{cause: activationErr, settlement: &ProviderSettlement{authority: a, pending: a.pendingProvider}}
	}
	a.releaseProviderReservation(p, string(state))
	if state != providerruntime.Committed {
		a.logProviderFailure(ctx, "publication", cmd, p.attempt, activationErr)
		_ = a.runtime.Abort(context.Background(), p.candidate)
		discardProviderCredentials(p)
		return receipt, activationErr
	}
	if p.command.material != nil {
		p.command.material.Discard()
	}
	if err = p.credentialBatch.MarkCommitted(); err != nil {
		return receipt, err
	}
	if err = a.config.ObserveProviderCommit(ctx, receipt); err != nil {
		return receipt, err
	}
	args := []any{"module", "config", "component", "provider-activation",
		"command_id", cmd.Config.CommandID, "attempt_id", p.attempt,
		"receipt_id", receipt.ReceiptID, "prior_revision", receipt.PriorRevision,
		"resulting_revision", receipt.ResultingRevision,
		"routes_published", len(p.candidate.Snapshot().Routes), "routes_unavailable", len(p.command.Excluded)}
	if try.Failed() {
		// Something failed under this automatic activation and was written at
		// INFO because it is retried (a route published unavailable goes to
		// route recovery): its cause reaches the retained log here, at every level.
		diag.LogDurable(a.log, "provider command applied", append(args, diag.Failure("retried_failure", try, nil))...)
		return receipt, nil
	}
	a.log.Info("provider command applied", args...)
	return receipt, nil
}

func (a *Authority) commitProvider(ctx context.Context, p *providerPreparation, proposal providerruntime.ActivationProposal) (config.ProviderCommandReceipt, providerruntime.CommitState, error) {
	empty := config.ProviderCommandReceipt{}
	handoff, err := providerHandoff(p, proposal)
	if err != nil {
		return empty, providerruntime.NotCommitted, err
	}
	p.handoff = handoff
	var receipt config.ProviderCommandReceipt
	validator := func(_ context.Context, request credentialauthority.ConfigValidationRequest) error {
		return a.config.ValidatePreparedCredentialMutation(p.prepared, request)
	}
	_, err = a.providers.Credentials.ApplyPreparedBatchJoined(ctx, p.credentialBatch, validator, func(sections map[string]any, check credentialauthority.PreparedBindingCheck) error {
		if err := a.checkProviderGrants(ctx, p, check); err != nil {
			return err
		}
		var err error
		publish := func() error {
			receipt, err = a.config.ApplyPreparedProviderCommand(ctx, p.prepared, handoff, sections)
			return err
		}
		if p.command.material != nil {
			return p.command.material.Join(sections, publish)
		}
		return publish()
	})
	if err != nil {
		return receipt, providerruntime.NotCommitted, err
	}
	return receipt, providerruntime.Committed, nil
}
