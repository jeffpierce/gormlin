package dag

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type taskAdmissionPlan struct {
	Command          seam.ChildCreateCommand
	Ordinal          int
	Dependencies     []seam.DAGDependencyRef
	ParentBinding    *seam.WorkBindingIntent
	ParentRouteModel *seam.RouteModelCoordinate
}
type preparedTaskAdmission struct {
	Plan     taskAdmissionPlan
	Prepared conversation.PreparedChildAdmission
}

// Dependency qualification currently needs conversation's WriteTx-only result
// reader. This first writer performs reads only and is rolled back before any
// Palace definition resolution. The final writer recomputes the whole plan.
func (s *Store) prepareTaskAdmission(ctx context.Context, producer *conversation.WorkProducer, runID, taskID seam.OpaqueID, retry bool) (preparedTaskAdmission, error) {
	var out preparedTaskAdmission
	attemptID, commandID := seam.NewOpaqueID(), seam.NewOpaqueID()
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return out, err
	}
	out.Plan, err = s.assembleTaskAdmissionTx(ctx, tx, producer, runID, taskID, retry, attemptID, commandID)
	closeErr := tx.Rollback()
	if err != nil {
		return out, err
	}
	if closeErr != nil {
		return out, closeErr
	}
	out.Prepared, err = s.conversations.PrepareChildAdmission(ctx, out.Plan.Command)
	return out, err
}

func (s *Store) assembleTaskAdmissionTx(ctx context.Context, tx *ledger.WriteTx, producer *conversation.WorkProducer,
	runID, taskID seam.OpaqueID, retry bool, attemptID, commandID seam.OpaqueID) (taskAdmissionPlan, error) {
	var plan taskAdmissionPlan
	run, err := s.loadRunAdmission(ctx, tx, runID)
	if err != nil {
		return plan, err
	}
	var specJSON, state, bindingJSON string
	var current sql.NullString
	if err = tx.QueryRow(ctx, "SELECT spec_json,state,current_attempt_id,binding_json FROM dag_tasks WHERE task_id=? AND run_id=?", string(taskID), string(runID)).Scan(&specJSON, &state, &current, &bindingJSON); err != nil {
		return plan, err
	}
	if !retry {
		if current.Valid && current.String != "" {
			return plan, held("active_attempt", "DAG task already has an attempt")
		}
		if state != "ready" && state != "held" {
			return plan, held("not_ready", "DAG task is not dependency-ready")
		}
	}
	var priorAttempts int
	if err = tx.QueryRow(ctx, "SELECT COUNT(*) FROM dag_attempts WHERE task_id=?", string(taskID)).Scan(&priorAttempts); err != nil {
		return plan, err
	}
	if state == "held" && priorAttempts > 0 && !retry {
		return plan, held("attempt_held", "The DAG task has an existing held attempt")
	}
	var spec seam.DAGTaskSpec
	if err = json.Unmarshal([]byte(specJSON), &spec); err != nil {
		return plan, err
	}
	if err = tx.QueryRow(ctx, "SELECT COALESCE(MAX(ordinal),0)+1 FROM dag_attempts WHERE task_id=?", string(taskID)).Scan(&plan.Ordinal); err != nil {
		return plan, err
	}
	if plan.Ordinal > maxAttempts {
		return plan, held("attempt_bound", "DAG task attempt limit reached")
	}
	plan.Dependencies, err = s.dependencyInputs(ctx, tx, producer, runID, taskID)
	if err != nil {
		return plan, err
	}
	selection, err := decodeDAGSelection(bindingJSON)
	if err != nil {
		return plan, invalid("binding_corrupt", "The saved DAG task binding is invalid")
	}
	binding, routeModel := selection.Binding, selection.RouteModel
	var currentRevision uint64
	if err = tx.QueryRow(ctx, "SELECT revision FROM configuration_active WHERE singleton=1").Scan(&currentRevision); err != nil {
		return plan, err
	}
	currentConfig, err := config.ReadRevisionTx(ctx, tx, currentRevision)
	if err != nil {
		return plan, err
	}
	if routeModel != nil {
		selected, selectErr := currentDAGRouteChoice(*routeModel, currentConfig)
		if selectErr != nil {
			return plan, selectErr
		}
		routeModel = &selected
		if err = s.configuration.ValidateWorkRouteModel(ctx, tx, currentRevision, *routeModel); err != nil {
			return plan, err
		}
	} else if err = s.configuration.ValidateWorkBinding(ctx, tx, currentRevision, binding); err != nil {
		return plan, err
	}
	if run.ParentRouteModel != nil {
		selected, selectErr := currentDAGRouteChoice(*run.ParentRouteModel, currentConfig)
		if selectErr != nil {
			return plan, selectErr
		}
		if err = s.configuration.ValidateWorkRouteModel(ctx, tx, currentRevision, selected); err != nil {
			return plan, err
		}
		plan.ParentRouteModel = &selected
	} else {
		if err = s.configuration.ValidateWorkBinding(ctx, tx, currentRevision, run.ParentBinding); err != nil {
			return plan, err
		}
		plan.ParentBinding = &run.ParentBinding
	}
	input, err := s.dependencyContent(ctx, tx, producer, spec.Instructions, plan.Dependencies)
	if err != nil {
		return plan, err
	}
	plan.Command = seam.ChildCreateCommand{CommandID: commandID, ProducerRevision: producerRevision,
		Source: run.Parent, Destination: run.Parent, ChildStandingAgentID: spec.StandingAgentID,
		Binding: binding, RouteModel: routeModel, ExpectedConfigRevision: currentRevision,
		Title: spec.Title, Input: input, OriginalAttachment: nil,
		Upstream: &seam.UpstreamWorkCoordinate{RunID: runID, TaskID: taskID, AttemptID: attemptID}}
	return plan, nil
}
