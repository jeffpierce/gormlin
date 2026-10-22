package config

import (
	"context"
	"encoding/json"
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
	// Read the durable receipt rather than trusting a caller-supplied outcome.
	tx, err := a.ledger.BeginRead(ctx)
	if err != nil {
		return r, err
	}
	var raw string
	err = tx.QueryRow(ctx, "SELECT receipt_json FROM configuration_actions WHERE command_id=? AND receipt_id=?", r.CommandID, r.ReceiptID).Scan(&raw)
	_ = tx.Close()
	if err != nil {
		return r, err
	}
	saved, err := decodeControlReceipt(raw)
	if err != nil {
		return r, err
	}
	a.logControlCommit(saved)
	a.logStandingElectionCommit(ctx, saved)
	return a.completeApply(ctx, saved)
}

func decodeControlReceipt(raw string) (seam.ConfigApplyReceipt, error) {
	var r seam.ConfigApplyReceipt
	err := json.Unmarshal([]byte(raw), &r)
	return r, err
}
