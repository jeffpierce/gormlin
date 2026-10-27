package config

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ControlDelegate is installed by trusted host composition before admitting
// commands. It owns coordinated runtime publication while this authority retains
// command validation, digest/replay, snapshot and transaction ownership.
type ControlDelegate func(context.Context, seam.ConfigApplyCommand) (seam.ConfigApplyReceipt, error)

// SetControlDelegate installs the sole coordinator once. It cannot be swapped or
// cleared during live operation. Legacy authorities retain their existing path.
func (a *Authority) SetControlDelegate(delegate ControlDelegate) error {
	if a == nil || a.ledger == nil || delegate == nil {
		return credentialConfigMismatch("control_delegate_invalid")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.controlDelegate != nil {
		return credentialConfigMismatch("control_delegate_already_set")
	}
	a.controlDelegate = delegate
	return nil
}

// ObserveControlCommit is called only after the outer commit is known durable
// and runtime publication is complete. Consumer acknowledgements are observations,
// never authority to undo or substitute a committed configuration revision.
func (a *Authority) ObserveControlCommit(ctx context.Context, r seam.ConfigApplyReceipt) (seam.ConfigApplyReceipt, error) {
	if a == nil || a.ledger == nil {
		return seam.ConfigApplyReceipt{}, credentialConfigMismatch("control_ledger_required")
	}
	// The outcome is the caller's own receipt from ApplyPreparedControlTx: no
	// receipt is stored anywhere to check it against. An applied outcome must
	// name the live revision or a later one.
	if r.Outcome == "applied" {
		if r.ResultingRevision == nil || *r.ResultingRevision > a.Current().Revision {
			return r, configError(seam.CodeConfigConflict, "observed_receipt_not_live", "The observed settings receipt is not the live configuration.")
		}
	}
	a.logControlCommit(r)
	return a.completeApply(ctx, r)
}
