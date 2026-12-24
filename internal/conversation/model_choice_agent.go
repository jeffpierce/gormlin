package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// SetConversationModelAndEffort saves the model and the effort of a chat's next
// message in one line, where the model menu saves them, so the menu shows the
// change. An empty effort returns the chat to the agent and Admin default. by
// is the agent that asked.
func (s *Store) SetConversationModelAndEffort(ctx context.Context, conversationID, by seam.OpaqueID, route seam.RouteModelIntent, effort string) error {
	if field := missingRouteModelField(route); field != "" {
		return catalogError(seam.CodeConfigInvalid, "model_choice_missing_"+field, "The selected model is missing "+field+".")
	}
	if effort != "" && !seam.ValidReasoningEffort(effort) {
		return catalogError(seam.CodeConfigInvalid, "model_choice_effort_invalid", "Choose an effort level the model reports, or an empty one for the default.")
	}
	if _, err := readCoordinate(ctx, conversationID); err != nil {
		return err
	}
	before, _, err := loadConversationChoice(ctx, conversationID)
	if err != nil {
		return err
	}
	revision, err := saveModelChoice(ctx, conversationID, route, effort)
	if err != nil {
		return err
	}
	var from string
	if before.route != nil {
		from = before.route.VendorModelID
	}
	s.log.Info("conversation.model_choice.agent_set", "module", "conversation", "receipt", true, "conversation_id", conversationID, "by", by,
		"from_model", from, "from_effort", before.effort, "vendor_model_id", route.VendorModelID, "account_id", route.AccountID,
		"route_instance_id", route.RouteInstanceID, "effort", effort, "revision", revision)
	return nil
}
