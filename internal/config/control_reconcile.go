package config

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ObservePreparedControl reads the active snapshot and exact command receipt in
// one read transaction. It does not notify consumers or publish a runtime. The
// coordinator uses it to distinguish prior/proposed state after an unknown commit.
func (a *Authority) ObservePreparedControl(ctx context.Context, p *PreparedControlChange) (Snapshot, seam.ConfigApplyReceipt, bool, error) {
	if a == nil || a.ledger == nil || p == nil || p.authority != a {
		return Snapshot{}, seam.ConfigApplyReceipt{}, false, credentialConfigMismatch("control_candidate_owner")
	}
	tx, err := a.ledger.BeginRead(ctx)
	if err != nil {
		return Snapshot{}, seam.ConfigApplyReceipt{}, false, err
	}
	defer tx.Close()
	var revision uint64
	if err = tx.QueryRow(ctx, "SELECT revision FROM configuration_active WHERE singleton=1").Scan(&revision); err != nil {
		return Snapshot{}, seam.ConfigApplyReceipt{}, false, err
	}
	snapshot, err := readRevision(ctx, tx, revision)
	if err != nil {
		return Snapshot{}, seam.ConfigApplyReceipt{}, false, err
	}
	var digest, raw string
	err = tx.QueryRow(ctx, "SELECT request_digest,receipt_json FROM configuration_actions WHERE command_id=?", p.command.CommandID).Scan(&digest, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return snapshot, seam.ConfigApplyReceipt{}, false, nil
	}
	if err != nil {
		return Snapshot{}, seam.ConfigApplyReceipt{}, false, err
	}
	if digest != p.digest {
		return snapshot, seam.ConfigApplyReceipt{}, false, configError(seam.CodeConfigConflict, "command_reused", "This settings command ID was already used for a different action.")
	}
	var receipt seam.ConfigApplyReceipt
	if err = json.Unmarshal([]byte(raw), &receipt); err != nil {
		return Snapshot{}, receipt, false, err
	}
	return snapshot, cloneControlReceipt(receipt), true, nil
}
