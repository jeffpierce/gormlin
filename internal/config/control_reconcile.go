package config

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ObservePreparedControl reads the live snapshot. found reports whether that
// snapshot is the one the prepared change produced (its resulting revision is
// live), in which case the prepared receipt is returned. It does not notify
// consumers or publish a runtime. Nothing is stored about a command, so a
// change that is not live is simply not found.
func (a *Authority) ObservePreparedControl(_ context.Context, p *PreparedControlChange) (Snapshot, seam.ConfigApplyReceipt, bool, error) {
	if a == nil || a.ledger == nil || p == nil || p.authority != a {
		return Snapshot{}, seam.ConfigApplyReceipt{}, false, credentialConfigMismatch("control_candidate_owner")
	}
	snapshot, err := a.activeSnapshot()
	if err != nil {
		return Snapshot{}, seam.ConfigApplyReceipt{}, false, err
	}
	live := p.next != nil && p.receipt.Outcome == "applied" && p.next.Revision == snapshot.Revision && snapshot.Source == p.command.Source
	a.log.Debug("prepared control change observed", "module", "config", "command_id", p.command.CommandID,
		"live_revision", snapshot.Revision, "live", live)
	if !live {
		return snapshot, seam.ConfigApplyReceipt{}, false, nil
	}
	return snapshot, cloneControlReceipt(p.receipt), true, nil
}
