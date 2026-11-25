package goals

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// MoveModelChoiceInheritor gives the chat a goal moves into the saved model of
// the chat it leaves when the destination has none, so the goal's own Resume
// has a provider selection to run on (gormlin_bugs:273). conversation.Store
// implements it and logs conversation.model_choice.inherited / inherit_skipped.
type MoveModelChoiceInheritor interface {
	InheritModelChoiceForGoalMove(ctx context.Context, goalID, from, to seam.OpaqueID) error
}

// SetMoveModelChoiceInheritor is composed before goal commands are admitted.
func (s *Store) SetMoveModelChoiceInheritor(inheritor MoveModelChoiceInheritor) {
	if s != nil {
		s.moveModelChoice = inheritor
	}
}

// inheritMovedChatModel runs inside applyMove after every refusal check. A
// failure never refuses the move: the goal still moves, and its Resume reports
// the missing model in plain words if the destination still has none.
func (s *Store) inheritMovedChatModel(ctx context.Context, goalID, commandID, from, to seam.OpaqueID) {
	if s.moveModelChoice == nil {
		s.log.Warn("goal move: destination chat model not checked", "module", "goals", "goal_id", goalID, "command_id", commandID,
			"from_conversation_id", from, "to_conversation_id", to, "cause", "model_choice_inheritor_not_composed",
			"effect", "a destination chat with no model keeps none; Resume asks for one")
		return
	}
	if from == to {
		return
	}
	if err := s.moveModelChoice.InheritModelChoiceForGoalMove(ctx, goalID, from, to); err != nil {
		s.log.Warn("goal move: destination chat model not inherited", "module", "goals", "goal_id", goalID, "command_id", commandID,
			"from_conversation_id", from, "to_conversation_id", to, "error", err.Error(),
			"effect", "the goal moved; a destination chat with no model keeps none and Resume asks for one")
	}
}
