package dag

import (
	"context"
	"encoding/hex"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) createParent(ctx context.Context, cmd seam.DAGCreateCommand) (seam.ConversationAttachment, seam.ConversationCoordinate, error) {
	var attachment seam.ConversationAttachment
	if cmd.Agent == nil {
		var err error
		attachment, err = s.conversations.ValidateAttachmentTx(ctx, nil, cmd.AttachmentCoordinate)
		if err != nil {
			return attachment, seam.ConversationCoordinate{}, err
		}
	} else {
		caller, err := s.conversations.ReadAcceptedToolCallerTx(ctx, nil, cmd.Agent.Actor)
		if err != nil {
			return attachment, seam.ConversationCoordinate{}, err
		}
		if caller.ConversationID != cmd.ConversationID || caller.ConversationHeadID != cmd.ExpectedHeadID ||
			caller.ExpectedConversationGeneration != cmd.ExpectedGeneration || cmd.Agent.Actor.PrincipalID != cmd.Endpoint.PrincipalID {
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
	parent, err := s.conversations.ReadConversationCoordinateTx(ctx, nil, cmd.ConversationID)
	if err == nil && (parent.HeadID != cmd.ExpectedHeadID || parent.Generation != cmd.ExpectedGeneration) {
		err = typed(seam.CodeGenerationStale, seam.PhaseValidation, "parent_stale", "The selected parent conversation is stale")
	}
	return attachment, parent, err
}

// ReplayDAGSubmission used to look a committed submission up by its command
// receipt. There are no receipts any more: a repeated submission is a new run.
// The caller is still qualified so a bad actor fails here, at the point of cause.
func (s *Store) ReplayDAGSubmission(ctx context.Context, _ seam.OpaqueID, source seam.DAGAgentSubmission) (seam.DAGMutation, bool, error) {
	if !validAgentSubmission(&source) {
		return seam.DAGMutation{}, false, invalid("agent_caller", "The Jobs system caller is incomplete.")
	}
	if _, err := s.conversations.ReadAcceptedToolCaller(ctx, source.Actor); err != nil {
		return seam.DAGMutation{}, false, err
	}
	return seam.DAGMutation{}, false, nil
}

func validAgentSubmission(agent *seam.DAGAgentSubmission) bool {
	if agent == nil {
		return false
	}
	digest, err := hex.DecodeString(agent.RequestDigest)
	return err == nil && len(digest) == 32 && agent.Actor.Endpoint == nil &&
		agent.Actor.OperationID != "" && agent.Actor.ToolCallID != "" && agent.Actor.PrincipalID != ""
}
