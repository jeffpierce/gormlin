package dag

import (
	"context"
	"encoding/json"
	"errors"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/ledger"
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
		s.log.Info("DAG create rebasing after concurrent configuration change", "command_id", cmd.CommandID, "attempt", attempt+1)
	}
	return out, err
}

func (s *Store) createDAGCurrent(ctx context.Context, cmd seam.DAGCreateCommand) (out seam.DAGMutation, err error) {
	if err = validateCreate(cmd); err != nil {
		return out, err
	}
	stage := "request_digest"
	defer func() {
		if err != nil {
			s.log.Warn("DAG create failed", "command_id", cmd.CommandID, "stage", stage, "cause", diagnosticCause(err))
		}
	}()
	d, _, err := createDigest(cmd)
	if err != nil {
		return out, err
	}
	stage = "replay_lookup"
	if out, found, lookupErr := s.replayCreate(ctx, cmd, d); lookupErr != nil || found {
		return out, lookupErr
	}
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
	stage = "begin_write"
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return out, err
	}
	defer func() { _ = tx.Rollback() }()
	var principal string
	err = tx.QueryRow(ctx, "SELECT principal_id FROM surface_endpoints WHERE endpoint_id=?", string(cmd.Endpoint.EndpointID)).Scan(&principal)
	if err != nil {
		return out, err
	}
	var priorDigest, priorJSON string
	err = tx.QueryRow(ctx, "SELECT request_digest,mutation_json FROM dag_commands WHERE command_id=? AND principal_id=?", string(cmd.CommandID), principal).Scan(&priorDigest, &priorJSON)
	if err == nil {
		if priorDigest != d {
			return out, conflict("command_changed", "The DAG command identity already names a different request")
		}
		out, err = scanMutation(priorJSON)
		if err == nil {
			out.Replayed = true
		}
		return out, err
	}
	if !sqlNoRows(err) {
		return out, err
	}
	if err = config.CheckRevisionTx(ctx, tx, cmd.ExpectedConfigRevision); err != nil {
		return out, err
	}
	if err = s.validateEndpointTx(ctx, tx, cmd.Endpoint); err != nil {
		return out, err
	}
	stage = "parent_attachment"
	attachment, parent, err := s.createParentTx(ctx, tx, cmd)
	if err != nil {
		return out, err
	}
	runWorkspace, err := s.createWorkspaceTx(ctx, tx, cmd, preparedWorkspace)
	if err != nil {
		return out, err
	}
	stage = "binding_validation"
	snap, err := config.ReadRevisionTx(ctx, tx, cmd.ExpectedConfigRevision)
	if err != nil {
		return out, err
	}
	var binding seam.WorkBindingIntent
	if cmd.ParentRouteModel != nil {
		if err = s.configuration.ValidateWorkRouteModel(ctx, tx, cmd.ExpectedConfigRevision, *cmd.ParentRouteModel); err != nil {
			return out, err
		}
	} else {
		binding, err = config.WorkBindingIntentFor(snap.Config, cmd.ParentBindingID)
		if err != nil {
			return out, err
		}
		if err = s.configuration.ValidateWorkBinding(ctx, tx, cmd.ExpectedConfigRevision, binding); err != nil {
			return out, err
		}
	}
	taskBindings := make(map[string]seam.WorkBindingIntent, len(cmd.Definition.Tasks))
	for _, spec := range cmd.Definition.Tasks {
		prepared := agents[spec.StandingAgentID]
		if prepared.err != nil {
			return out, prepared.err
		}
		definition, resolveErr := s.configuration.VerifyPreparedStandingAgentTx(ctx, tx, prepared.value)
		if resolveErr != nil {
			return out, resolveErr
		}
		if definition != nil && !definition.Enabled {
			return out, typed(seam.CodeAgentDisabled, seam.PhaseValidation, "task_agent_disabled", "The DAG task standing agent is disabled")
		}
		if spec.RouteModel != nil {
			if bindingErr := s.configuration.ValidateWorkRouteModel(ctx, tx, cmd.ExpectedConfigRevision, *spec.RouteModel); bindingErr != nil {
				return out, bindingErr
			}
		} else {
			taskBinding, bindingErr := config.WorkBindingIntentFor(snap.Config, spec.ModelBindingID)
			if bindingErr != nil {
				return out, bindingErr
			}
			if bindingErr = s.configuration.ValidateWorkBinding(ctx, tx, cmd.ExpectedConfigRevision, taskBinding); bindingErr != nil {
				return out, bindingErr
			}
			taskBindings[spec.Key] = taskBinding
		}
	}
	if err = tx.QueryRow(ctx, "SELECT principal_id FROM conversation_principals WHERE singleton=1").Scan(&principal); err != nil {
		return out, err
	}
	if principal != string(cmd.Endpoint.PrincipalID) {
		return out, invalid("principal_scope", "The endpoint principal is not the persistent principal")
	}
	definitionJSON, _ := json.Marshal(cmd.Definition)
	definitionDigest := rawDigest(definitionJSON)
	endpointJSON, _ := json.Marshal(cmd.Endpoint)
	runID := seam.NewOpaqueID()
	receipt := seam.NewOpaqueID()
	created := now()
	var sequence int64
	if err = tx.QueryRow(ctx, "SELECT COALESCE(MAX(sequence),0)+1 FROM dag_runs").Scan(&sequence); err != nil {
		return out, err
	}
	stage = "insert_run"
	parentRecord := dagSelection{Binding: binding, RouteModel: cmd.ParentRouteModel}
	parentBindingJSON, _ := json.Marshal(parentRecord)
	var attachmentID any
	if attachment.AttachmentID != "" {
		attachmentID = string(attachment.AttachmentID)
	}
	if _, err = tx.Exec(ctx, `INSERT INTO dag_runs(run_id,sequence,principal_id,endpoint_json,attachment_id,attachment_revision,parent_conversation_id,parent_standing_agent_id,parent_head_id,parent_generation,parent_binding_json,definition_digest,definition_json,title,state,revision,command_id,command_digest,created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, string(runID), sequence, principal, string(endpointJSON), attachmentID, attachment.Revision, string(parent.ConversationID), string(parent.StandingAgentID), string(parent.HeadID), parent.Generation, string(parentBindingJSON), definitionDigest, string(definitionJSON), cmd.Definition.Title, "pending", 1, string(cmd.CommandID), d, created); err != nil {
		return out, err
	}
	if cmd.Agent != nil {
		if _, err = tx.Exec(ctx, `UPDATE dag_runs SET caller_operation_id=?,caller_tool_call_id=?,caller_request_digest=? WHERE run_id=?`, string(cmd.Agent.Actor.OperationID), cmd.Agent.Actor.ToolCallID, cmd.Agent.RequestDigest, string(runID)); err != nil {
			return out, err
		}
	}
	if err = s.retainRunWorkspaceTx(ctx, tx, runID, runWorkspace); err != nil {
		return out, err
	}
	stage = "insert_tasks"
	ids := make(map[string]seam.OpaqueID, len(cmd.Definition.Tasks))
	for _, spec := range cmd.Definition.Tasks {
		id := seam.NewOpaqueID()
		ids[spec.Key] = id
		state := "pending"
		if len(spec.DependsOn) == 0 {
			state = "ready"
		}
		b, marshalErr := json.Marshal(spec)
		if marshalErr != nil {
			return out, marshalErr
		}
		bindingJSON, marshalErr := json.Marshal(dagSelection{Binding: taskBindings[spec.Key], RouteModel: spec.RouteModel})
		if marshalErr != nil {
			return out, marshalErr
		}
		if _, err = tx.Exec(ctx, "INSERT INTO dag_tasks(task_id,run_id,task_key,spec_json,binding_json,state) VALUES(?,?,?,?,?,?)", string(id), string(runID), spec.Key, string(b), string(bindingJSON), state); err != nil {
			return out, err
		}
	}
	stage = "insert_edges"
	for _, spec := range cmd.Definition.Tasks {
		for _, dep := range spec.DependsOn {
			if _, err = tx.Exec(ctx, "INSERT INTO dag_edges(run_id,parent_task_id,child_task_id) VALUES(?,?,?)", string(runID), string(ids[dep]), string(ids[spec.Key])); err != nil {
				return out, err
			}
		}
	}
	stage = "record_command"
	catRev, err := s.bump(ctx, tx)
	if err != nil {
		return out, err
	}
	if err = s.appendLog(ctx, tx, runID, "run_created", "", "", ""); err != nil {
		return out, err
	}
	out = seam.DAGMutation{SchemaVersion: seam.DAGMutationSchema, CommandID: cmd.CommandID, ReceiptID: receipt, RunID: runID, Revision: catRev, Disposition: "created"}
	if err = s.storeCommand(ctx, tx, cmd.Endpoint.PrincipalID, cmd.CommandID, d, out); err != nil {
		return out, err
	}
	stage = "commit"
	if err = tx.Commit(); err != nil {
		return out, err
	}
	return out, nil
}

func (s *Store) validateEndpointTx(ctx context.Context, tx *ledger.WriteTx, e seam.SurfaceEndpoint) error {
	return s.conversations.ValidateEndpointTx(ctx, tx, e)
}

func createDigest(cmd seam.DAGCreateCommand) (string, []byte, error) {
	if cmd.Agent != nil {
		return agentCreateDigest(cmd)
	}
	type wire struct {
		Endpoint seam.SurfaceEndpoint  `json:"endpoint"`
		Command  seam.DAGCreateCommand `json:"command"`
	}
	return digest(wire{cmd.Endpoint, cmd})
}
