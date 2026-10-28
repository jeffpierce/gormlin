package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) createParent(ctx context.Context, cmd seam.DAGCreateCommand) (seam.ConversationAttachment, seam.ConversationCoordinate, error) {
	var attachment seam.ConversationAttachment
	if cmd.Agent == nil {
		var err error
		attachment, err = s.conversations.ValidateAttachmentTx(ctx, cmd.AttachmentCoordinate)
		if err != nil {
			return attachment, seam.ConversationCoordinate{}, err
		}
	} else {
		caller, err := s.conversations.ReadAcceptedToolCallerTx(ctx, cmd.Agent.Actor)
		if err != nil {
			return attachment, seam.ConversationCoordinate{}, err
		}
		if caller.ConversationID != cmd.ConversationID || caller.ConversationHeadID != cmd.ExpectedHeadID ||
			caller.ExpectedConversationGeneration != cmd.ExpectedGeneration {
			return attachment, seam.ConversationCoordinate{}, invalid("agent_parent", "The Jobs system parent differs from this accepted agent operation.")
		}
		if caller.SelectedRouteModel != nil {
			if cmd.ParentRouteModel == nil || !seam.SameRouteModelSelection(caller.SelectedRouteModel.RouteModelIntent, cmd.ParentRouteModel.RouteModelIntent) || cmd.ParentBindingID != "" {
				return attachment, seam.ConversationCoordinate{}, invalid("agent_result_route", "The Jobs system result route differs from the accepted parent selection.")
			}
		} else if cmd.ParentRouteModel != nil || caller.SelectedBinding.ModelBindingID != cmd.ParentBindingID {
			return attachment, seam.ConversationCoordinate{}, invalid("agent_result_binding", "The Jobs system result binding differs from the accepted parent selection.")
		}
	}
	parent, err := s.conversations.ReadConversationCoordinateTx(ctx, cmd.ConversationID)
	if err == nil && (parent.HeadID != cmd.ExpectedHeadID || parent.Generation != cmd.ExpectedGeneration) {
		err = typed(seam.CodeGenerationStale, seam.PhaseValidation, "parent_stale", "The selected parent conversation is stale")
	}
	return attachment, parent, err
}

func validAgentSubmission(agent *seam.DAGAgentSubmission) bool {
	if agent == nil {
		return false
	}
	return agent.Actor.OperationID != "" && agent.Actor.ToolCallID != ""
}
