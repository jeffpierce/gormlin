package conversation

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const dagHoldWakeProducer = "dag.hold"

func (s *Store) AdmitDAGHoldWake(ctx, lifetime context.Context, principal seam.OpaqueID, submitter seam.ConversationCoordinate,
	revision uint64, hold seam.InboxDAGHold, input seam.Content) {
	admit := func() (seam.WakeAdmission, error) {
		var wake seam.WakeAdmission
		if principal == "" || submitter.StandingAgentID == "" || submitter.ConversationID == "" {
			return wake, producerUnavailable("dag_hold_submitter_unqualified")
		}
		// Main is the standing agent's canonical route. An expired submitter or
		// a submission from another chat uses that same agent's current Main.
		route, err := s.ReadAgentRoute(ctx, submitter.StandingAgentID)
		if err != nil {
			return wake, err
		}
		target := route.Target
		wake.Destination = target
		if target.StandingAgentID != submitter.StandingAgentID {
			return wake, producerUnavailable("dag_hold_main_owner_mismatch")
		}
		if target.ConversationID != submitter.ConversationID {
			dagHoldLog(s.log, hold, target.ConversationID, "").Warn("DAG hold inbox using current Main",
				"submitter_conversation_id", submitter.ConversationID, "cause", "submitter_is_not_current_main")
		}

		ctx, flush := stateNotificationScope(ctx)
		defer flush()
		lease, err := s.homes.ConversationLifecycle().Acquire(ctx, string(target.ConversationID))
		if err != nil {
			return wake, err
		}
		defer lease.Release()

		commandID := seam.NewOpaqueID()
		identity := seam.WorkProducerIdentity{Kind: dagHoldWakeProducer, ResourceID: commandID,
			PrincipalID: principal, StandingAgentID: target.StandingAgentID, ConversationID: target.ConversationID}
		producer, err := s.NewWorkProducer(lifetime, identity, func(_ context.Context, _ seam.WorkProducerIdentity, _ int64) error {
			return checkAgentMain(target.StandingAgentID, target.ConversationID)
		})
		if err != nil {
			return wake, err
		}
		out, err := s.AdmitInboxWake(ctx, producer, seam.WakeCreateCommand{CommandID: commandID, ProducerRevision: 1,
			Source: target, Destination: target, ExpectedConfigRevision: revision, Input: input,
			InboxOrigin: seam.InboxOriginDAGHold, InboxSourceRef: "DAG hold notice", InboxDAGHold: &hold})
		if out.Destination.ConversationID == "" {
			out.Destination = target
		}
		return out, err
	}
	wake, err := admit()
	log := dagHoldLog(s.log, hold, wake.Destination.ConversationID, wake.WorkOriginID)
	if err != nil {
		log.Warn("DAG hold inbox refused", "submitter_conversation_id", submitter.ConversationID,
			"standing_agent_id", submitter.StandingAgentID, "cause", admissionErrorCause(err), "effect", "operator notice remains available")
		return
	}
	log.Info("DAG hold inbox enqueued")
}

func dagHoldLog(log *slog.Logger, hold seam.InboxDAGHold, conversation, item seam.OpaqueID) *slog.Logger {
	return log.With("module", "dag", "receipt", true, "run_id", hold.RunID, "task_id", hold.TaskID,
		"hold_id", hold.HoldID, "generation", hold.Generation, "conversation_id", conversation, "item_id", item)
}

func (s *Store) logDAGHoldDelivery(item seam.InboxItem, batchSize int) {
	log := dagHoldLog(s.log, *item.DAGHold, item.ConversationID, item.ItemID).With("operation_id", item.OperationID, "batch_size", batchSize)
	switch item.State {
	case seam.InboxStateDelivered:
		log.Info("DAG hold inbox delivered")
	case seam.InboxStateFailed, seam.InboxStateCancelled, seam.InboxStateRemoved:
		log.Warn("DAG hold inbox refused", "cause", item.Cause, "state", item.State)
	}
}
