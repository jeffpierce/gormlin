package conversation

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Why a chat inherited (or did not inherit) another chat's model; the
// "cause" key on conversation.model_choice.inherited / inherit_skipped.
const (
	inheritCauseNewChat  = "new_chat"
	inheritCauseGoalMove = "goal_move"
)

// inheritModelChoice gives `to` the exact saved provider selection (account,
// route, payer, model, mode) of `from`, unless `to` already has a saved
// selection of its own. Only the selection is copied: effort and window stay
// at the new chat's own defaults. A failure is logged and returned; the
// callers treat it as "the chat has no model yet", never as a reason to fail
// the create or move that asked for it.
func (s *Store) inheritModelChoice(ctx context.Context, from, to seam.OpaqueID, cause string, fields ...any) error {
	began := time.Now()
	base := append([]any{"module", "conversation", "cause", cause, "from_conversation_id", from, "to_conversation_id", to}, fields...)
	base = base[:len(base):len(base)] // each log line below appends its own keys to a fresh copy
	skipped := func(reason string) {
		s.log.Info("conversation.model_choice.inherit_skipped", append(base, "reason", reason, "ms", time.Since(began).Milliseconds())...)
	}
	if from == "" || from == to {
		skipped("no_source_conversation")
		return nil
	}
	source, found, err := loadConversationChoice(ctx, from)
	if err != nil {
		s.log.Warn("conversation.model_choice.inherit_failed", append(base, "stage", "read_source", "error", err.Error(),
			"effect", "the new chat has no model of its own; it uses the agent preference or Admin default if one is set")...)
		return err
	}
	if !found || source.route == nil || !source.route.SelectionComplete() {
		skipped("source_has_no_saved_selection")
		return nil
	}
	selection := *source.route
	_, next, changed, err := mutateConversationChoice(ctx, to, func(prior liveModelChoice, _ bool) (liveModelChoice, bool) {
		if prior.route != nil && prior.route.SelectionComplete() {
			return prior, false
		}
		prior.route = routeModelIntentPointer(selection)
		return prior, true
	})
	if err != nil {
		s.log.Warn("conversation.model_choice.inherit_failed", append(base, "stage", "save_target", "error", err.Error(),
			"effect", "the new chat has no model of its own; it uses the agent preference or Admin default if one is set")...)
		return err
	}
	if !changed {
		skipped("target_has_saved_selection")
		return nil
	}
	s.log.Info("conversation.model_choice.inherited", append(base, "pool_id", selection.PoolID, "account_id", selection.AccountID,
		"route_instance_id", selection.RouteInstanceID, "billing_lane_id", selection.BillingLaneID,
		"vendor_model_id", selection.VendorModelID, "execution_mode", selection.ExecutionMode,
		"revision", next.revision, "ms", time.Since(began).Milliseconds())...)
	return nil
}

// InheritModelChoiceForGoalMove gives the chat a goal is moving into the
// saved model of the chat it is leaving when the destination would otherwise
// have none (no saved selection, agent preference or Admin default), so the
// goal's own Resume has a provider selection to run on (gormlin_bugs:273).
// A destination that already resolves a model keeps it.
func (s *Store) InheritModelChoiceForGoalMove(ctx context.Context, goalID, from, to seam.OpaqueID) error {
	current, err := s.ReadConversationModelChoice(ctx, seam.SurfaceEndpoint{}, to, nil)
	if err != nil {
		s.log.Warn("conversation.model_choice.inherit_failed", "module", "conversation", "cause", inheritCauseGoalMove, "goal_id", goalID,
			"from_conversation_id", from, "to_conversation_id", to, "stage", "read_target", "error", err.Error(),
			"effect", "the destination chat's model is unchanged")
		return err
	}
	if current.RouteModel != nil {
		s.log.Info("conversation.model_choice.inherit_skipped", "module", "conversation", "cause", inheritCauseGoalMove, "goal_id", goalID,
			"from_conversation_id", from, "to_conversation_id", to, "reason", "target_has_model", "target_source", current.Source)
		return nil
	}
	return s.inheritModelChoice(ctx, from, to, inheritCauseGoalMove, "goal_id", goalID)
}
