package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) createParent(ctx context.Context, cmd seam.DAGCreateCommand) (seam.ConversationAttachment, seam.ConversationCoordinate, error) {
	var attachment seam.ConversationAttachment
	if cmd.Agent == nil {
		var err error
		attachment, err = s.conversations.ValidateAttachment(ctx, cmd.AttachmentCoordinate)
		if err != nil {
			return attachment, seam.ConversationCoordinate{}, err
		}
	} else {
		caller, err := s.conversations.ReadAcceptedToolCaller(ctx, cmd.Agent.Actor)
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
	// The run's parent is the conversation as it is now. A head that moved since
	// the submitter looked (a message landed, a compaction) is not a reason to
	// refuse the run: results go to the conversation's current head either way.
	parent, err := s.conversations.ReadConversationCoordinate(ctx, cmd.ConversationID)
	if err == nil && (parent.HeadID != cmd.ExpectedHeadID || parent.Generation != cmd.ExpectedGeneration) {
		s.log.Info("DAG create uses the parent conversation's current head", "module", "dag", "command_id", cmd.CommandID,
			"conversation_id", cmd.ConversationID, "observed_head_id", cmd.ExpectedHeadID, "observed_generation", cmd.ExpectedGeneration,
			"current_head_id", parent.HeadID, "current_generation", parent.Generation, "agent", cmd.Agent != nil,
			"effect", "the run is created under the current head")
	}
	return attachment, parent, err
}

func validAgentSubmission(agent *seam.DAGAgentSubmission) bool {
	if agent == nil {
		return false
	}
	return agent.Actor.OperationID != "" && agent.Actor.ToolCallID != ""
}
