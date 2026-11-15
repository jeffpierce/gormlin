package providerhost

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/provideractivation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Kept in process only. Pending activation owns candidate cleanup until its
// exact outcome is known; no material rollback runs across an uncertain commit.
type accountKeyRecovery struct {
	request seam.ProviderAccountUpdate
	plan    accountUpdatePlan
	receipt config.ProviderCommandReceipt
	pending *provideractivation.ProviderSettlement
}

// Caller holds the account-admin gate. Recover before planning a new request.
func (a *AccountAdmin) recoverAccountKey(ctx context.Context) error {
	recovery := a.keyRecovery
	if recovery == nil {
		return nil
	}
	if recovery.pending != nil {
		receipt, err := recovery.pending.Reconcile(ctx)
		if err != nil {
			// Reconciliation may have published successfully but failed a consumer
			// notification. Preserve the committed key in that case too.
			live := a.resources.Runtime.Diagnostics()
			if receipt.Outcome != "applied" {
				receipt = recovery.receipt
			}
			if live.Held || receipt.Outcome != "applied" || live.ActiveRevision != receipt.ResultingRevision {
				return accountError(seam.CodeRouteUnavailable, "account_activation_pending")
			}
		}
		if receipt.Outcome == "applied" {
			a.markProbeSaved(recovery.plan.probe, receipt.ResultingRevision)
			if recovery.plan.settle != nil {
				recovery.plan.settle()
			}
			a.keyRecovery = nil
			recovered := seam.ProviderAccountUpdateReply{}
			a.afterApplied(ctx, recovery.request, recovery.plan, &recovered)
			a.log.Info("account key publication reconciled", "module", "credential", "command_id", recovery.request.CommandID, "account_id", recovery.request.AccountID, "revision", receipt.ResultingRevision, "outcome", "applied")
			return nil
		}
		if recovery.plan.probe != nil {
			recovery.plan.probe.SaveState = "unsaved"
			recovery.plan.probe.SaveCause = "publication_not_committed"
			a.retainProbeOutcome(recovery.plan.probe)
			a.log.Warn("openai-compat probe not saved after reconciliation", "module", "providerhost", "command_id", recovery.request.CommandID, "account_id", recovery.request.AccountID, "route_instance_id", recovery.plan.probe.RouteID, "effect", "external observation was not repeated")
		}
		recovery.pending = nil
	}
	if err := a.rollbackKey(ctx, recovery.request, recovery.plan, "recovery_retry"); err != nil {
		return err
	}
	a.keyRecovery = nil
	return nil
}
