package config

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) ReadConfig(ctx context.Context) (seam.ConfigView, error) {
	snapshot, err := a.Read(ctx)
	if err != nil {
		return seam.ConfigView{}, err
	}
	agents, refusals, err := a.readStandingAgents(ctx, snapshot)
	if err != nil {
		return seam.ConfigView{}, err
	}
	registeredModules := seam.Registry()
	debugRegistry := make([]string, 0, len(registeredModules))
	for _, module := range registeredModules {
		debugRegistry = append(debugRegistry, string(module))
	}
	state, err := a.execRuntimeState(ctx, snapshot.Revision)
	if err != nil {
		return seam.ConfigView{}, err
	}
	faces := ClonePalaceToolFaces(snapshot.Config.PalaceToolFaces)
	for i := range faces {
		// Legacy stored faces may omit families. The read wire always carries
		// an array: no selected families is [], including for migrated faces.
		if faces[i].Families == nil {
			faces[i].Families = []string{}
		}
	}
	return seam.ConfigView{ExecRuntimes: cloneExecRuntimes(snapshot.Config.Tools.ExecRuntimes), ExecRuntimeState: state,
		Composer: composerSettings(snapshot.Config), Revision: snapshot.Revision, Rules: append([]seam.RequestLimitRule{}, snapshot.Config.RequestLimits...), TimeRules: append([]seam.TimeLimitRule{}, snapshot.Config.TimeLimits...), MoneyRules: append([]seam.MoneyLimitRule{}, snapshot.Config.MoneyLimits...), Accounts: projectAccounts(snapshot.Config), DebugModules: append([]string{}, snapshot.Config.DebugModules...), SkillsDirectories: EffectiveSkillDirectories(snapshot.Config), PalaceToolFaces: faces, PalaceProfiles: seam.ClonePalaceProfiles(snapshot.Config.PalaceProfiles), MCPServers: projectMCPServerViews(snapshot.Config.MCPServers), BillingSources: cloneBillingSources(snapshot.Config.BillingSources), ReviewCoAuthorLines: append([]string{}, snapshot.Config.ReviewCoAuthorLines...), DebugModuleRegistry: debugRegistry, StandingAgents: agents, StandingAgentRefusals: refusals,
		General: generalSettings(snapshot.Config)}, nil
}

func (a *Authority) ApplyConfig(ctx context.Context, cmd seam.ConfigApplyCommand) (seam.ConfigApplyReceipt, error) {
	a.mu.RLock()
	delegate := a.controlDelegate
	a.mu.RUnlock()
	if delegate != nil {
		receipt, err := delegate(ctx, cloneControlCommand(cmd))
		if err == nil {
			a.logPlanCreditSet(cmd, receipt)
		}
		return receipt, err
	}
	if a.ledger == nil {
		return seam.ConfigApplyReceipt{}, configError(seam.CodePolicyUnavailable, "ledger_missing", "Durable configuration is unavailable.")
	}
	prepared, resolved, err := a.PrepareCurrentControlChange(ctx, cmd)
	if err != nil {
		return seam.ConfigApplyReceipt{}, err
	}
	if resolved.ExpectedRevision != cmd.ExpectedRevision {
		a.log.Info("configuration action rebased on current settings", "module", "config", "command_id", cmd.CommandID,
			"submitted_revision", cmd.ExpectedRevision, "current_revision", resolved.ExpectedRevision)
	}
	tx, err := a.ledger.BeginWrite(ctx)
	if err != nil {
		return seam.ConfigApplyReceipt{}, err
	}
	defer tx.Rollback()
	receipt, err := a.ApplyPreparedControlTx(ctx, tx, prepared)
	if err != nil {
		return receipt, err
	}
	if prepared.replay {
		_ = tx.Rollback()
		return a.completeApply(ctx, receipt)
	}
	if err = tx.Commit(); err != nil {
		return receipt, err
	}
	a.logControlCommit(receipt)
	a.logPlanCreditSet(cmd, receipt)
	// Once per applied edit, after the commit: the prepared view of the list.
	if next, ok := prepared.Snapshot(); ok {
		a.logPalaceToolFacesApplied(receipt, prepared.facesBefore, next.Config.PalaceToolFaces)
	}
	a.logStandingElectionCommit(ctx, receipt)
	return a.completeApply(ctx, receipt)
}

func (a *Authority) completeApply(ctx context.Context, r seam.ConfigApplyReceipt) (seam.ConfigApplyReceipt, error) {
	if r.Outcome != "applied" {
		return r, nil
	}
	if saved, ok, err := a.savedConsumerResult(ctx, r.CommandID); err != nil {
		return r, err
	} else if ok {
		r.ConsumerErrors = saved
		return r, nil
	}
	if _, err := a.readWithConsumerErrors(ctx); err != nil {
		r.ConsumerErrors = append(r.ConsumerErrors, err.Error())
		a.log.Error("configuration local apply failed", "module", "config", "receipt", true, "command_id", r.CommandID, "receipt_id", r.ReceiptID, "cause", err.Error())
	}
	// The first completed local acknowledgement is retained for exact retries.
	// Later observations remain separate append-only consumer events.
	if err := a.saveConsumerResult(r); err != nil {
		return r, err
	}
	return r, nil
}

var _ seam.ConfigControl = (*Authority)(nil)
