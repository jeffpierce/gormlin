package conversation

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func workerRosterProducerResourceMissing(ctx context.Context, principal seam.OpaqueID, admission seam.ChildAdmission, openErr error) (bool, error) {
	if principal == "" || admission.Producer.PrincipalID != principal {
		return false, producerUnavailable("worker_roster_principal_identity")
	}
	var typed seam.TypedError
	if admission.Producer.Kind != MessageWorkProducerKind || !errors.As(openErr, &typed) || typed.UnderlyingCause.Type != "message_operation_not_in_process" {
		return false, nil
	}
	_, present, err := joinDispatchIntent(ctx, admission.Producer.ResourceID)
	if err != nil {
		return false, err
	}
	return !present, nil
}

// Retain qualified enrollment, stop, and rollover facts without a live parent.
func readWorkerRosterMissingParentFacts(ctx context.Context, s *Store, admission seam.ChildAdmission, inv *workInvocationStored, row *seam.WorkerRosterRow) (*seam.WorkOperatorStopReceipt, error) {
	childStop, err := readChildStopForIdentity(ctx, s, admission.Producer, admission.WorkOriginID)
	if err != nil {
		return nil, err
	}
	if childStop != nil {
		return nil, admissionProtocol("child_stop_invocation_present", "A stopped child already has an accepted invocation.")
	}
	operatorStop, err := readWorkOperatorStopForIdentity(ctx, admission.Producer, admission.WorkOriginID, s.transcriptFiles)
	if err != nil {
		return nil, err
	}
	enrollment, err := s.readExecutionEnrollment(ctx, admission.WorkOriginID, admission.Producer)
	if isExecutionEnrollmentMissing(err) {
		return operatorStop, nil
	}
	if err != nil {
		return nil, err
	}
	target, err := readCoordinate(ctx, enrollment.Target.ConversationID)
	if err != nil {
		if s.rosterTargetGone(ctx, row, enrollment.Target.ConversationID, err) {
			return operatorStop, nil
		}
		return nil, err
	}
	if target.StandingAgentID != enrollment.Target.StandingAgentID {
		return nil, generationStale("execution_target_identity")
	}
	row.CurrentTarget = &target
	commandID, phase, successorJSON, found, err := joinRolloverForSourceOperation(ctx, seam.OpaqueID(inv.OperationID))
	if err != nil {
		return nil, err
	}
	if found {
		row.RolloverCommandID = seam.OpaqueID(commandID)
		switch phase {
		case "started", "handoff_ready":
			row.RolloverPending = true
		case "committed":
			var committed seam.ConversationCoordinate
			if json.Unmarshal([]byte(successorJSON), &committed) != nil || committed.ConversationID == "" || committed.StandingAgentID != enrollment.Target.StandingAgentID {
				return nil, admissionProtocol("work_rollover_successor", "The committed work successor is invalid.")
			}
			successor, err := readCoordinate(ctx, committed.ConversationID)
			if err != nil {
				if s.rosterTargetGone(ctx, row, committed.ConversationID, err) {
					return operatorStop, nil
				}
				return nil, err
			}
			if successor.StandingAgentID != committed.StandingAgentID {
				return nil, admissionProtocol("work_rollover_successor", "The committed work successor is unavailable.")
			}
			row.CurrentTarget = &successor
		}
	}
	plan, _, err := readExecutionPlan(ctx, admission.WorkOriginID)
	if err != nil {
		return nil, err
	}
	if plan != nil && (plan.ProducerRevision != enrollment.Command.ProducerRevision || plan.Target.StandingAgentID != row.CurrentTarget.StandingAgentID) {
		return nil, admissionProtocol("execution_plan_scope", "The plan is outside its enrollment scope.")
	}
	return operatorStop, nil
}

func observeRosterActivity(ctx context.Context, s *Store, row *seam.WorkerRosterRow) {
	if row.State != seam.WorkerRosterUnavailable || s.activityReader == nil {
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
