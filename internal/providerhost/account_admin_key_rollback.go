package providerhost

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// rollbackKey discards a known-unpublished candidate after activation refusal.
// Uncertain publications are owned by their reconciliation handle instead.
func (a *AccountAdmin) rollbackKey(ctx context.Context, request seam.ProviderAccountUpdate, plan accountUpdatePlan, activationCause string) error {
	if plan.rollback == nil {
		return nil
	}
	restoreCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	_, err := plan.rollback(restoreCtx)
	if err != nil {
		a.log.Error("replacement key disposal failed", "effect", "candidate retained for recovery before another account change", "module", "credential",
			"receipt", true, "command_id", request.CommandID, "account_id", request.AccountID, "source_id", plan.keySource,
			"activation_cause", activationCause, "cause", "material_restore_failed")
		return accountError(seam.CodeCredentialUnavailable, "account_key_rollback_failed")
	}
	a.log.Info("replacement key candidate discarded", "module", "credential", "receipt", true, "command_id", request.CommandID,
		"account_id", request.AccountID, "source_id", plan.keySource, "activation_cause", activationCause, "outcome", "active_material_unchanged")
	return nil
}
