package config

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ControlDelegate is installed by trusted host composition before admitting
// commands. It owns coordinated runtime publication while this authority retains
// command validation, snapshot and publication ownership.
type ControlDelegate func(context.Context, seam.ConfigApplyCommand) (seam.ConfigApplyReceipt, error)

// SetControlDelegate installs the sole coordinator once. It cannot be swapped or
// cleared during live operation. Legacy authorities retain their existing path.
func (a *Authority) SetControlDelegate(delegate ControlDelegate) error {
	if a == nil || a.homes == nil || delegate == nil {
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
	if a == nil || a.homes == nil {
		return seam.ConfigApplyReceipt{}, credentialConfigMismatch("control_authority_unavailable")
	}
	a.logControlCommit(r)
	return a.completeApply(ctx, r)
}
