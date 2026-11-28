package message

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// endReservationRefusal writes the one turn event of a GUI command the
// reservation refused before send opened its turn, such as a duplicate of a
// command already admitted. The reservation's replay fence is unchanged.
func (a *Authority) endReservationRefusal(ctx context.Context, cmd seam.SendCommand, err error) {
	a.endEntryRefusal(ctx, cmd, "command_reservation", err)
}

// endWorkEntry writes the one turn event of a SendWork call that stopped
// before send opened a turn: a replay of an operation Prepare already
// settled (noop, no effect here), or a refusal at the named stage.
func (a *Authority) endWorkEntry(ctx context.Context, cmd seam.SendCommand, stage string, res seam.WorkSendResult, err error) {
	if err != nil {
		a.endEntryRefusal(ctx, cmd, stage, err)
		return
	}
	_, turn := a.startTurn(ctx, res.Accepted.OperationID, cmd)
	turn.Set("entry_stage", stage)
	turn.Set("decision", "replay")
	turn.Set("replay_of", "work_prepare_replay")
	turn.Set("replay_operation_id", string(res.Accepted.OperationID))
	turn.Set("replay_state", string(res.Accepted.State))
	turn.SetOutcome(seam.UnitOutcomeNoop)
	turn.SetEffect(seam.EffectNone)
	turn.End(nil)
}

// endEntryRefusal: a typed refusal is a routine refused turn unless its error
// asks for an operator; any other error keeps its cause and fails the turn.
func (a *Authority) endEntryRefusal(ctx context.Context, cmd seam.SendCommand, stage string, err error) {
	_, turn := a.startTurn(ctx, "", cmd)
	turn.Set("refusal_stage", stage)
	var typed seam.TypedError
	if errors.As(err, &typed) {
		turn.SetEffect(seam.EffectNone)
		noteSendDecision(turn, seam.Accepted{State: seam.AcceptanceRejected, Error: &typed}, "")
		turn.End(nil)
		return
	}
	turn.End(&err)
}
