package dag

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func submit(ctx context.Context, cfg Config, call tools.ToolCall, p params, actor seam.LiveControlActor, accepted seam.Accepted) (seam.DAGMutation, error) {
	var out seam.DAGMutation
	canonical, _ := json.Marshal(p)
	sum := sha256.Sum256(canonical)
	source := seam.DAGAgentSubmission{Actor: actor, RequestDigest: hex.EncodeToString(sum[:])}
	if replay, ok := cfg.Control.(seam.DAGAgentReplay); ok {
		if result, found, err := replay.ReplayDAGSubmission(ctx, commandID(actor), source); found || err != nil {
			return result, err
		}
	}
	snapshot, err := cfg.ReadConfig(ctx)
	if err != nil {
		return out, err
	}
	cmd := seam.DAGCreateCommand{AttachmentCoordinate: seam.AttachmentCoordinate{Endpoint: cfg.Endpoint, ConversationID: accepted.ConversationID},
		CommandID: commandID(actor), ExpectedHeadID: accepted.ConversationHeadID, ExpectedGeneration: accepted.ExpectedConversationGeneration,
		ExpectedConfigRevision: snapshot.Revision, ParentRouteModel: seam.CloneRouteModelCoordinate(accepted.SelectedRouteModel),
		Agent: &source, Definition: seam.DAGDefinition{Title: p.Title}}
	if cmd.ParentRouteModel == nil {
		cmd.ParentBindingID = accepted.SelectedBinding.ModelBindingID
	}
	for _, task := range p.Tasks {
		spec := seam.DAGTaskSpec{Key: task.Key, Title: task.Title, StandingAgentID: task.StandingAgentID, Instructions: task.Instructions, DependsOn: task.DependsOn}
		if spec.Title == "" {
			spec.Title = task.Key
		}
		if task.BindingID != "" && task.RouteModel != nil {
			return out, errors.New("Jobs system task must choose either route_model or model_binding_id")
		}
		selected := task.RouteModel
		if selected == nil && task.BindingID == "" && accepted.SelectedRouteModel != nil {
			selected = &accepted.SelectedRouteModel.RouteModelIntent
		}
		if selected != nil {
			if cfg.QualifyRouteModel == nil {
				return out, errors.New("Jobs system route-model authority unavailable")
			}
			choice, _, refusal := cfg.QualifyRouteModel(ctx, seam.ConfigRevisionInt(int64(snapshot.Revision)), *selected)
			if refusal != nil {
				return out, refusal
			}
			if !seam.SameRouteModelSelection(choice.RouteModelIntent, *selected) || !choice.ProvenanceValid() {
				return out, errors.New("Jobs system route qualification changed the selected account, route, payer, model or mode")
			}
			spec.RouteModel = seam.CloneRouteModelCoordinate(&choice)
		} else {
			spec.ModelBindingID = task.BindingID
			if spec.ModelBindingID == "" {
				spec.ModelBindingID = cmd.ParentBindingID
			}
		}
		cmd.Definition.Tasks = append(cmd.Definition.Tasks, spec)
	}
	return cfg.Control.CreateDAG(ctx, cmd)
}
