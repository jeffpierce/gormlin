package provideractivation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/config"
)

// maxDeltaRebases bounds how often one command is re-applied to newer live
// settings. Each rebase means another writer published in between; past this
// the last cause is returned with a log line rather than looping forever.
const maxDeltaRebases = 16

// ProviderDelta names the one change a provider command makes (enroll one
// account, disable/enable/remove one account, replace one key, reactivate some
// routes...) and how to make it again on newer settings. A command carries
// the whole next provider graph, so a command built on an older revision must
// never be published over a newer one (that would drop a just-added account or
// orphan its credential). Instead of refusing, the coordinator calls Rebuild on
// the live settings and publishes that. Jeff's ruling gormlin:189: a sign-in is
// never discarded and an unrelated settings change never refuses.
type ProviderDelta struct {
	Op        string
	AccountID string
	RouteIDs  []string
	// Rebuild re-applies the change to live and returns the command to publish.
	// It runs outside the activation gate, so it may read settings, credentials
	// and the runtime; it must not publish. Its real guards (the identity
	// already exists, the target changed) are returned as its error.
	Rebuild func(ctx context.Context, live config.Snapshot) (ProviderCommand, error)
}

// WithDelta attaches the delta the coordinator re-applies to live settings.
func (c ProviderCommand) WithDelta(d ProviderDelta) ProviderCommand {
	d.RouteIDs = append([]string(nil), d.RouteIDs...)
	c.delta = &d
	return c
}

func (c ProviderCommand) rebasable() bool { return c.delta != nil && c.delta.Rebuild != nil }

// applyProviders takes the gate once per attempt. A command whose base revision
// is not the live one is re-applied to the live settings first (outside the
// gate, so Rebuild may read anything); a publication that finds the settings
// moved under it (a writer that ran before provider control was installed)
// is re-applied the same way. Nothing here refuses because settings changed.
func (a *Authority) applyProviders(ctx context.Context, input ProviderCommand, bootstrap, automatic bool) (config.ProviderCommandReceipt, error) {
	cmd, base, rebases := input, input.Config.ExpectedRevision, 0
	for {
		if err := a.take(ctx); err != nil {
			return config.ProviderCommandReceipt{}, err
		}
		live := a.config.Current().Revision
		stale := live != cmd.Config.ExpectedRevision
		var receipt config.ProviderCommandReceipt
		var err error
		if stale && !cmd.rebasable() {
			a.log.Info("provider command built on older settings and carries no delta", "module", "config", "component", "provider-activation",
				"command_id", cmd.Config.CommandID, "base_revision", cmd.Config.ExpectedRevision, "live_revision", live,
				"cause", config.ProviderBaseMovedCause, "effect", "not published; publishing it would replace newer provider settings")
			err = failure(config.ProviderBaseMovedCause)
		} else if !stale {
			receipt, err = a.applyProvidersHeld(ctx, cmd, bootstrap, automatic)
		}
		// Only an unpublished command is re-applied: an applied receipt with a
		// later observation error, or an uncertain commit, is never repeated.
		moved := stale || (err != nil && receipt.Outcome != "applied" && PendingSettlement(err) == nil &&
			(config.IsProviderBaseMoved(err) || a.config.Current().Revision != cmd.Config.ExpectedRevision))
		a.release()
		if err == nil && !stale {
			a.logDeltaApplied(cmd, base, rebases, receipt)
			return receipt, nil
		}
		if !moved || !cmd.rebasable() {
			return receipt, err
		}
		if rebases >= maxDeltaRebases {
			a.log.Warn("provider delta still behind the live settings after repeated rebases", "module", "config", "component", "provider-activation",
				"command_id", cmd.Config.CommandID, "op", cmd.delta.Op, "account_id", cmd.delta.AccountID, "rebases", rebases,
				"effect", "the change was not published; try it again")
			return receipt, err
		}
		next, rebuildErr := a.rebaseDelta(ctx, cmd)
		if rebuildErr != nil {
			return config.ProviderCommandReceipt{}, rebuildErr
		}
		cmd, rebases = next, rebases+1
	}
}

func (a *Authority) rebaseDelta(ctx context.Context, cmd ProviderCommand) (ProviderCommand, error) {
	d := cmd.delta
	live, err := a.config.Read(ctx)
	if err != nil {
		return ProviderCommand{}, err
	}
	next, err := d.Rebuild(ctx, live)
	if err != nil {
		a.log.Info("provider delta could not be re-applied to the current settings", "module", "config", "component", "provider-activation",
			"command_id", cmd.Config.CommandID, "op", d.Op, "account_id", d.AccountID, "route_ids", d.RouteIDs,
			"base_revision", cmd.Config.ExpectedRevision, "live_revision", live.Revision, "cause", err.Error())
		return ProviderCommand{}, err
	}
	next.delta, next.control = d, cmd.control
	if next.material == nil {
		next.material = cmd.material
	}
	a.log.Info("provider delta rebased onto current settings", "module", "config", "component", "provider-activation",
		"command_id", next.Config.CommandID, "op", d.Op, "account_id", d.AccountID, "route_ids", d.RouteIDs,
		"base_revision", cmd.Config.ExpectedRevision, "live_revision", next.Config.ExpectedRevision)
	return next, nil
}

func (a *Authority) logDeltaApplied(cmd ProviderCommand, base uint64, rebases int, receipt config.ProviderCommandReceipt) {
	op, account, routes := "", "", []string(nil)
	if cmd.delta != nil {
		op, account, routes = cmd.delta.Op, cmd.delta.AccountID, cmd.delta.RouteIDs
	}
	if op == "" {
		return
	}
	a.log.Info("provider delta applied", "module", "config", "component", "provider-activation", "receipt", true,
		"command_id", cmd.Config.CommandID, "op", op, "account_id", account, "route_ids", routes, "receipt_id", receipt.ReceiptID,
		"base_revision", base, "revision_before", receipt.PriorRevision, "revision_after", receipt.ResultingRevision, "rebases", rebases)
}
