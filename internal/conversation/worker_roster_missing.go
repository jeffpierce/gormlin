package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func workerRosterProducerResourceMissingTx(ctx context.Context, tx catalogReader, principal seam.OpaqueID, admission seam.ChildAdmission) (bool, error) {
	key, err := producerKey(admission.Producer)
	if err != nil {
		return false, err
	}
	var savedKey, kind, resource, savedPrincipal, standing, conversation, originKind string
	err = tx.QueryRow(ctx, `SELECT producer_key,producer_kind,resource_id,principal_id,standing_agent_id,producer_conversation_id,origin_kind
	 FROM work_origins WHERE work_origin_id=? AND principal_id=?`, string(admission.WorkOriginID), string(principal)).Scan(
		&savedKey, &kind, &resource, &savedPrincipal, &standing, &conversation, &originKind)
	if err != nil {
		return false, err
	}
	identity := admission.Producer
	if originKind != "child" || savedKey != key || kind != identity.Kind || resource != string(identity.ResourceID) ||
		savedPrincipal != string(principal) || identity.PrincipalID != principal || standing != string(identity.StandingAgentID) ||
		conversation != string(identity.ConversationID) {
		return false, admissionProtocol("worker_roster_producer_identity", "The retained child producer identity is inconsistent.")
	}
	var present int
	if err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM dispatch_intents WHERE operation_id=?)", string(identity.ResourceID)).Scan(&present); err != nil {
		return false, err
	}
	return present == 0, nil
}

// Retain qualified enrollment, stop, and rollover facts without a live parent.
func readWorkerRosterMissingParentFacts(ctx context.Context, s *Store, tx catalogReader, admission seam.ChildAdmission, inv *workInvocationStored, row *seam.WorkerRosterRow) (*seam.WorkOperatorStopReceipt, error) {
	childStop, err := readChildStopForIdentityTx(ctx, tx, admission.Producer, admission.WorkOriginID)
	if err != nil {
		return nil, err
	}
	if childStop != nil {
		return nil, admissionProtocol("child_stop_invocation_present", "A stopped child already has an accepted invocation.")
	}
	operatorStop, err := readWorkOperatorStopForIdentityTx(ctx, tx, admission.Producer, admission.WorkOriginID, s.transcriptFiles)
	if err != nil {
		return nil, err
	}
	key, err := producerKey(admission.Producer)
	if err != nil {
		return nil, err
	}
	enrollment, err := s.readExecutionEnrollment(ctx, tx, key, admission.WorkOriginID)
	if isExecutionEnrollmentMissing(err) {
		return operatorStop, nil
	}
	if err != nil {
		return nil, err
	}
	target, err := coordinateTx(ctx, tx, enrollment.Target.ConversationID)
	if err != nil {
		return nil, err
	}
	if target.StandingAgentID != enrollment.Target.StandingAgentID {
		return nil, generationStale("execution_target_identity")
	}
	row.CurrentTarget = &target
	var commandID, phase, successorJSON string
	err = tx.QueryRow(ctx, "SELECT command_id,phase,COALESCE(successor_json,'') FROM conversation_context_rollovers WHERE source_operation_id=?", inv.OperationID).Scan(&commandID, &phase, &successorJSON)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if err == nil {
		row.RolloverCommandID = seam.OpaqueID(commandID)
		switch phase {
		case "started", "handoff_ready":
			row.RolloverPending = true
		case "committed":
			var committed seam.ConversationCoordinate
			if json.Unmarshal([]byte(successorJSON), &committed) != nil || committed.ConversationID == "" || committed.StandingAgentID != enrollment.Target.StandingAgentID {
				return nil, admissionProtocol("work_rollover_successor", "The committed work successor is invalid.")
			}
			successor, err := coordinateTx(ctx, tx, committed.ConversationID)
			if err != nil {
				return nil, err
			}
			if successor.StandingAgentID != committed.StandingAgentID {
				return nil, admissionProtocol("work_rollover_successor", "The committed work successor is unavailable.")
			}
			row.CurrentTarget = &successor
		}
	}
	plan, _, err := readExecutionPlan(ctx, tx, admission.WorkOriginID)
	if err != nil {
		return nil, err
	}
	if plan != nil && (plan.ProducerRevision != enrollment.Command.ProducerRevision || plan.Target.StandingAgentID != row.CurrentTarget.StandingAgentID) {
		return nil, admissionProtocol("execution_plan_scope", "The plan is outside its enrollment scope.")
	}
	return operatorStop, nil
}

func observeRosterActivity(ctx context.Context, s *Store, row *seam.WorkerRosterRow) {
	if row.State != seam.WorkerRosterUnknown || s.activityReader == nil {
		return
	}
	snap, err := s.activityReader.ReadAgentWork(ctx, row.StandingAgentID)
	if err != nil || !snap.Available || snap.Closing {
		return
	}
	currentConversation := row.ConversationID
	if row.CurrentTarget != nil {
		currentConversation = row.CurrentTarget.ConversationID
	}
	for _, active := range snap.Operations {
		if active.OperationID == row.OperationID && active.ConversationID == currentConversation && active.StandingAgentID == row.StandingAgentID {
			row.State = rosterActiveState(active.State)
			row.Reason = "host_activity_observed"
			if row.State == seam.WorkerRosterRunning {
				row.ProviderWait = active.ProviderWait
			}
			return
		}
	}
}
