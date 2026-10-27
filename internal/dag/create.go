package dag

import (
	"context"
	"encoding/json"
	"errors"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// dagSelection decodes both historical binding-only rows and new route-model
// rows without rewriting accepted legacy work.
type dagSelection struct {
	Binding    seam.WorkBindingIntent     `json:"binding"`
	RouteModel *seam.RouteModelCoordinate `json:"route_model,omitempty"`
}

func decodeDAGSelection(raw string) (dagSelection, error) {
	var selection dagSelection
	if json.Unmarshal([]byte(raw), &selection) == nil && (selection.Binding != (seam.WorkBindingIntent{}) || selection.RouteModel != nil) {
		return selection, nil
	}
	if err := json.Unmarshal([]byte(raw), &selection.Binding); err != nil {
		return selection, err
	}
	return selection, nil
}
func validDAGRouteChoice(choice *seam.RouteModelCoordinate) bool {
	if choice == nil || !choice.RouteModelIntent.Complete() || !choice.ProvenanceValid() || !utf8.ValidString(choice.VendorModelID) || len(choice.VendorModelID) > 512 {
		return false
	}
	for _, value := range []string{string(choice.AccountID), string(choice.RouteInstanceID), string(choice.RouteTypeID), string(choice.CredentialReference), string(choice.BillingLaneID), string(choice.ObservationID)} {
		if !boundedDAGText(value, 512) {
			return false
		}
	}
	return true
}

func (s *Store) CreateDAG(ctx context.Context, cmd seam.DAGCreateCommand) (out seam.DAGMutation, err error) {
	for attempt := 0; attempt < 4; attempt++ {
		out, err = s.createDAGCurrent(ctx, cmd)
		var typedErr seam.TypedError
		if !errors.As(err, &typedErr) || typedErr.Code != seam.CodeConfigStale {
			return out, err
		}
		s.log.Info("DAG create rebasing after concurrent configuration change", "module", "dag", "command_id", cmd.CommandID, "attempt", attempt+1)
	}
	return out, err
}

func (s *Store) createDAGCurrent(ctx context.Context, cmd seam.DAGCreateCommand) (out seam.DAGMutation, err error) {
	if err = validateCreate(cmd); err != nil {
		return out, err
	}
	stage := "validate"
	defer func() {
		if err != nil {
			s.log.Warn("DAG create failed", "module", "dag", "command_id", cmd.CommandID, "stage", stage, "cause", diagnosticCause(err))
		}
	}()
	current, err := s.configuration.Read(ctx)
	if err != nil {
		return out, err
	}
	cmd, err = rebaseDAGCreateChoices(cmd, current)
	if err != nil {
		return out, err
	}
	preparedWorkspace, err := s.prepareGUIWorkspace(ctx, cmd)
	if err != nil {
		return out, err
	}
	stage = "agent_preparation"
	agents := s.prepareCreateAgents(ctx, cmd)
	stage = "validate_endpoint"
	if err = config.CheckRevisionTx(ctx, nil, cmd.ExpectedConfigRevision); err != nil {
		return out, err
	}
	if err = s.conversations.ValidateEndpointTx(ctx, nil, cmd.Endpoint); err != nil {
		return out, err
	}
	stage = "parent_attachment"
	attachment, parent, err := s.createParent(ctx, cmd)
	if err != nil {
		return out, err
	}
	runWorkspace, err := s.createWorkspace(ctx, cmd, preparedWorkspace)
	if err != nil {
		return out, err
	}
	stage = "binding_validation"
	snap, err := config.ReadRevisionTx(ctx, nil, cmd.ExpectedConfigRevision)
	if err != nil {
		return out, err
	}
	var binding seam.WorkBindingIntent
	if cmd.ParentRouteModel != nil {
		if err = s.configuration.ValidateWorkRouteModel(ctx, nil, cmd.ExpectedConfigRevision, *cmd.ParentRouteModel); err != nil {
			return out, err
		}
	} else {
		binding, err = config.WorkBindingIntentFor(snap.Config, cmd.ParentBindingID)
		if err != nil {
			return out, err
		}
		if err = s.configuration.ValidateWorkBinding(ctx, nil, cmd.ExpectedConfigRevision, binding); err != nil {
			return out, err
		}
	}
	taskBindings := make(map[string]seam.WorkBindingIntent, len(cmd.Definition.Tasks))
	for _, spec := range cmd.Definition.Tasks {
		prepared := agents[spec.StandingAgentID]
		if prepared.err != nil {
			return out, prepared.err
		}
		definition, resolveErr := s.configuration.VerifyPreparedStandingAgentTx(ctx, nil, prepared.value)
		if resolveErr != nil {
			return out, resolveErr
		}
		if definition != nil && !definition.Enabled {
			return out, typed(seam.CodeAgentDisabled, seam.PhaseValidation, "task_agent_disabled", "The DAG task standing agent is disabled")
		}
		if spec.RouteModel != nil {
			if bindingErr := s.configuration.ValidateWorkRouteModel(ctx, nil, cmd.ExpectedConfigRevision, *spec.RouteModel); bindingErr != nil {
				return out, bindingErr
			}
		} else {
			taskBinding, bindingErr := config.WorkBindingIntentFor(snap.Config, spec.ModelBindingID)
			if bindingErr != nil {
				return out, bindingErr
			}
			if bindingErr = s.configuration.ValidateWorkBinding(ctx, nil, cmd.ExpectedConfigRevision, taskBinding); bindingErr != nil {
				return out, bindingErr
			}
			taskBindings[spec.Key] = taskBinding
		}
	}
	stage = "build_run"
	definitionJSON, _ := json.Marshal(cmd.Definition)
	run := &runDoc{RunID: seam.NewOpaqueID(), Principal: string(cmd.Endpoint.PrincipalID), Endpoint: cmd.Endpoint,
		AttachmentID: string(attachment.AttachmentID), AttachmentRevision: int64(attachment.Revision), Parent: parent,
		ParentBinding: dagSelection{Binding: binding, RouteModel: cmd.ParentRouteModel}, DefinitionDigest: rawDigest(definitionJSON),
		Definition: definitionJSON, Title: cmd.Definition.Title, State: "pending", Revision: 1, CreatedAt: now(), Workspace: runWorkspace}
	if cmd.Agent != nil {
		run.CallerOperationID, run.CallerToolCallID, run.CallerRequestHash = string(cmd.Agent.Actor.OperationID), cmd.Agent.Actor.ToolCallID, cmd.Agent.RequestDigest
	}
	ids := make(map[string]seam.OpaqueID, len(cmd.Definition.Tasks))
	for _, spec := range cmd.Definition.Tasks {
		id := seam.NewOpaqueID()
		ids[spec.Key] = id
		state := "pending"
		if len(spec.DependsOn) == 0 {
			state = "ready"
		}
		run.Tasks = append(run.Tasks, &taskDoc{ID: id, Key: spec.Key, Spec: spec, Binding: dagSelection{Binding: taskBindings[spec.Key], RouteModel: spec.RouteModel}, State: state})
	}
	for _, spec := range cmd.Definition.Tasks {
		for _, dep := range spec.DependsOn {
			run.Edges = append(run.Edges, edgeDoc{Parent: ids[dep], Child: ids[spec.Key]})
		}
	}
	run.appendLog("run_created", "", "", "", "")
	stage = "write_run"
	if err = s.insert(run); err != nil {
		return out, err
	}
	if run.Workspace != nil {
		s.log.Info("Jobs workspace captured", "module", "dag", "run_id", run.RunID, "workspace_source", run.Workspace.Selection.Source,
			"workspace_revision", run.Workspace.Selection.Revision, "workspace_config_revision", run.Workspace.ConfigRevision)
	}
	out = seam.DAGMutation{SchemaVersion: seam.DAGMutationSchema, CommandID: cmd.CommandID, ReceiptID: seam.NewOpaqueID(), RunID: run.RunID, Revision: s.catalogRevision(), Disposition: "created"}
	s.log.Info("DAG run created", "module", "dag", "run_id", run.RunID, "sequence", run.Sequence, "tasks", len(run.Tasks), "config_revision", cmd.ExpectedConfigRevision)
	return out, nil
}
