package conversation

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// recordLiveControlRefusal preserves a deterministic no-effect receipt while
// leaving the accepted target JSON untouched. It is only used before an
// issued effect; infrastructure errors still roll back and return normally.
func recordLiveControlRefusal(ctx context.Context, tx *ledger.WriteTx, command seam.LiveControlCommand, reason string) error {
	if liveControlStateRank(command.State) >= liveControlStateRank(seam.LiveControlIssued) {
		return admissionConflict("live_control_effect", "An issued live-control action cannot be refused as no effect.")
	}
	now := time.Now().UTC()
	previousState := command.State
	result := seam.LiveControlResult{State: seam.LiveControlRefused, NoEffect: true, Reason: reason, Target: command.Target, FinishedAt: now}
	body, err := json.Marshal(result)
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE live_control_commands SET state=?,updated_at=?,result_json=? WHERE command_id=? AND result_json IS NULL`, seam.LiveControlRefused, now.Format(time.RFC3339Nano), string(body), string(command.CommandID)); err != nil {
		return err
	}
	command.State, command.UpdatedAt, command.Result = seam.LiveControlRefused, now, &result
	return appendLiveControlTransition(ctx, tx, command, previousState, seam.LiveControlRefused, "refused_no_effect", &result)
}
