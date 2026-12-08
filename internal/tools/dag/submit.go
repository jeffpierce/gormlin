package dag

import (
	"context"
	"errors"
	"log/slog"
	"slices"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func submit(ctx context.Context, cfg Config, call tools.ToolCall, p params, actor seam.LiveControlActor, accepted seam.Accepted) (seam.DAGMutation, error) {
	var out seam.DAGMutation
	source := seam.DAGAgentSubmission{Actor: actor}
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
		spec := seam.DAGTaskSpec{Key: task.Key, Title: task.Title, StandingAgentID: task.StandingAgentID, Instructions: task.Instructions, DependsOn: task.DependsOn, Effort: task.Effort, Reviews: task.Reviews}
		if spec.Reviews != "" && !slices.Contains(spec.DependsOn, spec.Reviews) {
			spec.DependsOn = append(append([]string(nil), spec.DependsOn...), spec.Reviews)
		}
		if spec.Title == "" {
			spec.Title = task.Key
		}
		if task.BindingID != "" && task.RouteModel != nil {
			return out, errors.New("Jobs system task must choose either route_model or model_binding_id")
		}
		selected := task.RouteModel
		usesRunDefault := selected == nil && task.BindingID == "" && p.RouteModel != nil
		if usesRunDefault {
			selected = p.RouteModel
		} else if selected == nil && task.BindingID == "" && accepted.SelectedRouteModel != nil {
			selected = &accepted.SelectedRouteModel.RouteModelIntent
		}
		if selected != nil && selected.IsPool() {
			// A pool is resolved to one member when the task is admitted.
			spec.RouteModel = &seam.RouteModelCoordinate{RouteModelIntent: *selected, ObservationProvenance: seam.RouteModelObservationUnavailable}
		} else if selected != nil {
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
		if usesRunDefault {
			slog.DebugContext(ctx, "DAG task selected run route default", "module", "dag", "operation_id", actor.OperationID,
				"command_id", cmd.CommandID, "config_revision", snapshot.Revision, "task_key", task.Key,
				"pool_id", selected.PoolID, "account_id", selected.AccountID, "route_instance_id", selected.RouteInstanceID,
				"billing_lane_id", selected.BillingLaneID, "vendor_model_id", selected.VendorModelID, "cause", "task_route_unspecified")
		}
		cmd.Definition.Tasks = append(cmd.Definition.Tasks, spec)
	}
	return cfg.Control.CreateDAG(ctx, cmd)
}
