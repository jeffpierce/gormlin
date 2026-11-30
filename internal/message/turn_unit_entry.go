package message

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/diag"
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
	_, turn := a.startTurn(ctx, res.Accepted.OperationID, commandOrAccepted(cmd, res.Accepted))
	turn.Set("entry_stage", stage)
	turn.Set("decision", "replay")
	turn.Set("replay_of", "work_prepare_replay")
	turn.Set("replay_operation_id", string(res.Accepted.OperationID))
	turn.Set("replay_state", string(res.Accepted.State))
	turn.SetOutcome(seam.UnitOutcomeNoop)
	turn.SetEffect(seam.EffectNone)
	noteSavedPendingDecision(ctx, turn, res.Accepted)
	endTurn(turn)
}

// noteSavedPendingDecision turns a replay's noop into what it did when the
// call that produced it finished saving a decision an earlier call left
// pending: the decision is now committed in the transcript.
func noteSavedPendingDecision(ctx context.Context, turn *diag.Unit, replay seam.Accepted) {
	d, saved := seam.WorkDecisionSavesFrom(ctx).SavedFor(replay.OperationID)
	if !saved {
		return
	}
	turn.Set("decision", "replay_saved_pending_decision")
	turn.Set("work_decision_id", string(d.DecisionID))
	turn.Set("work_decision_receipt_id", string(d.ReceiptID))
	turn.Set("work_decision_outcome", string(d.Outcome))
	turn.SetOutcome(seam.UnitOutcomeCompleted)
	keepTurnEffect(turn, seam.EffectCommitted)
}

// endEntryRefusal: a typed refusal is a routine refused turn unless its error
// asks for an operator. A retry that could not hand off held work changed
// nothing here; the work stays held and its own turn records how it ends. Any
// other error keeps its cause and fails the turn.
func (a *Authority) endEntryRefusal(ctx context.Context, cmd seam.SendCommand, stage string, err error) {
	_, turn := a.startTurn(ctx, "", cmd)
	turn.Set("refusal_stage", stage)
	var unsettled *seam.WorkAdmissionUnsettledError
	if errors.As(err, &unsettled) {
		turn.Set("decision", "retry_not_handed_off")
		turn.Set("retained_operation_id", string(unsettled.OperationID))
		turn.SetOutcome(seam.UnitOutcomeHeld)
		turn.SetEffect(seam.EffectNone)
		setTurnCauseValue(turn, unsettledCause(unsettled))
		endTurn(turn)
		return
	}
	var typed seam.TypedError
	if errors.As(err, &typed) {
		turn.SetEffect(seam.EffectNone)
		noteSendDecision(turn, seam.Accepted{State: seam.AcceptanceRejected, Error: &typed}, "")
		endTurn(turn)
		return
	}
	causeFromReturnedError(turn, err)
	turn.End(&err)
}

// commandOrAccepted fills a prepared replay's empty command from the retained
// acceptance, so its event names the conversation and command it replays.
func commandOrAccepted(cmd seam.SendCommand, accepted seam.Accepted) seam.SendCommand {
	if cmd.ConversationID != "" || cmd.CommandID != "" {
		return cmd
	}
	cmd.ConversationID, cmd.CommandID = accepted.ConversationID, accepted.CommandID
	cmd.StandingAgentID, cmd.MessageID = accepted.StandingAgentID, accepted.MessageID
	cmd.ConversationHeadID, cmd.ExpectedConversationGeneration = accepted.ConversationHeadID, accepted.ExpectedConversationGeneration
	return cmd
}
