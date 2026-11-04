package providerhost

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// rollbackKey puts the stored key back exactly as it was when the activation
// that was to carry a replacement key did not apply. Without it a failed
// activation would leave the new key (possibly another payer's) stored under
// the account with no applied receipt, read at the next restart. It returns a
// distinct error only when the restore itself fails, because then the stored
// key and the account's applied state really do disagree.
func (a *AccountAdmin) rollbackKey(ctx context.Context, request seam.ProviderAccountUpdate, plan accountUpdatePlan, activationCause string) error {
	if plan.rollback == nil {
		return nil
	}
	restoreCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	priorExisted, err := plan.rollback(restoreCtx)
	if err != nil {
		a.log.Error("replacement key rollback failed: the stored key changed but the account's activation did not", "effect", "the stored key and the account's applied state disagree until the key is re-entered", "module", "credential",
			"receipt", true, "command_id", request.CommandID, "account_id", request.AccountID, "source_id", plan.keySource,
			"activation_cause", activationCause, "cause", "material_restore_failed")
		return accountError(seam.CodeCredentialUnavailable, "account_key_rollback_failed")
	}
	restored := "prior_key_restored"
	if !priorExisted {
		restored = "stored_key_removed"
	}
	a.log.Info("replacement key rolled back", "module", "credential", "receipt", true, "command_id", request.CommandID,
		"account_id", request.AccountID, "source_id", plan.keySource, "activation_cause", activationCause, "outcome", restored)
	return nil
}
