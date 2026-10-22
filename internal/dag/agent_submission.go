package dag

import (
	"context"
	"encoding/hex"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) createParentTx(ctx context.Context, tx *ledger.WriteTx, cmd seam.DAGCreateCommand) (seam.ConversationAttachment, seam.ConversationCoordinate, error) {
	var attachment seam.ConversationAttachment
	if cmd.Agent == nil {
		var err error
		attachment, err = s.conversations.ValidateAttachmentTx(ctx, tx, cmd.AttachmentCoordinate)
		if err != nil {
			return attachment, seam.ConversationCoordinate{}, err
		}
	} else {
		caller, err := s.conversations.ReadAcceptedToolCallerTx(ctx, tx, cmd.Agent.Actor)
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
	parent, err := s.conversations.ReadConversationCoordinateTx(ctx, tx, cmd.ConversationID)
	if err == nil && (parent.HeadID != cmd.ExpectedHeadID || parent.Generation != cmd.ExpectedGeneration) {
		err = typed(seam.CodeGenerationStale, seam.PhaseValidation, "parent_stale", "The selected parent conversation is stale")
	}
	return attachment, parent, err
}

// Agent replay is keyed by the original accepted operation/tool and canonical
// arguments. It precedes provider/configuration/Palace lookups, so a committed
// submission can be reread without redispatching or changing its destination.
func (s *Store) ReplayDAGSubmission(ctx context.Context, command seam.OpaqueID, source seam.DAGAgentSubmission) (seam.DAGMutation, bool, error) {
	var out seam.DAGMutation
	if !validAgentSubmission(&source) {
		return out, false, invalid("agent_caller", "The Jobs system caller is incomplete.")
	}
	if _, err := s.conversations.ReadAcceptedToolCaller(ctx, source.Actor); err != nil {
		return out, false, err
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return out, false, err
	}
	defer tx.Close()
	var principal, operation, call, request, reply string
	err = tx.QueryRow(ctx, `SELECT c.principal_id,r.caller_operation_id,r.caller_tool_call_id,r.caller_request_digest,c.mutation_json
 FROM dag_commands c JOIN dag_runs r ON r.command_id=c.command_id WHERE c.command_id=?`, string(command)).Scan(&principal, &operation, &call, &request, &reply)
	if sqlNoRows(err) {
		return out, false, nil
	}
	if err != nil {
		return out, false, err
	}
	if principal != string(source.Actor.PrincipalID) || operation != string(source.Actor.OperationID) || call != source.Actor.ToolCallID || request != source.RequestDigest {
		return out, true, conflict("agent_command_changed", "This Jobs system tool call already names a different submission.")
	}
	out, err = scanMutation(reply)
	out.Replayed = true
	return out, true, err
}

func agentCreateDigest(cmd seam.DAGCreateCommand) (string, []byte, error) {
	source := cmd.Agent
	cmd.Agent = nil
	cmd.Endpoint = seam.SurfaceEndpoint{}
	cmd.ExpectedConfigRevision = 0
	cmd.ParentRouteModel = stableAgentChoice(cmd.ParentRouteModel)
	cmd.Definition.Tasks = append([]seam.DAGTaskSpec(nil), cmd.Definition.Tasks...)
	for i := range cmd.Definition.Tasks {
		cmd.Definition.Tasks[i].RouteModel = stableAgentChoice(cmd.Definition.Tasks[i].RouteModel)
	}
	return digest(struct {
		Source  *seam.DAGAgentSubmission `json:"source"`
		Command seam.DAGCreateCommand    `json:"command"`
	}{source, cmd})
}

func stableAgentChoice(choice *seam.RouteModelCoordinate) *seam.RouteModelCoordinate {
	if choice == nil {
		return nil
	}
	out := *seam.CloneRouteModelCoordinate(choice)
	out.RouteGeneration, out.CredentialGeneration, out.ConfigurationRevision = 0, 0, 0
	out.CredentialReference, out.ObservationID = "", ""
	out.Capabilities, out.ObservationAt, out.ObservationProvenance = nil, time.Time{}, ""
	return &out
}

func validAgentSubmission(agent *seam.DAGAgentSubmission) bool {
	if agent == nil {
		return false
	}
	digest, err := hex.DecodeString(agent.RequestDigest)
	return err == nil && len(digest) == 32 && agent.Actor.Endpoint == nil &&
		agent.Actor.OperationID != "" && agent.Actor.ToolCallID != "" && agent.Actor.PrincipalID != ""
}
