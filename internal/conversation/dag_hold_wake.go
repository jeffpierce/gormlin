package conversation

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const dagHoldWakeProducer = "dag.hold"

// SetDAGNoticeOwner installs the Jobs authority that owes the parent its run
// notices. It is set once, before the store is shared. lost is told of an
// admitted notice that its reader never got, before the item is settled.
func (s *Store) SetDAGNoticeOwner(lost func(context.Context, seam.OpaqueID, seam.InboxDAGHold) error) {
	s.dagNoticeLost = lost
}

// AdmitDAGHoldWake puts one notice about a Jobs run in the inbox of the run
// owner's current Main. id is the notice's own: it becomes the inbox item, so
// admitting the same notice again finds it and adds nothing, also when it was
// delivered before a restart. A refusal is returned: the run still owes the
// notice (internal/dag parent_notice.go).
func (s *Store) AdmitDAGHoldWake(ctx, lifetime context.Context, id, principal seam.OpaqueID, submitter seam.ConversationCoordinate,
	revision uint64, hold seam.InboxDAGHold, input seam.Content) error {
	known := false
	admit := func() (seam.WakeAdmission, error) {
		var wake seam.WakeAdmission
		if id == "" || principal == "" || submitter.StandingAgentID == "" || submitter.ConversationID == "" {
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
		// What an earlier process queued must be back before this looks for it.
		if err := s.RestoreDurableInbox(ctx); err != nil {
			return wake, err
		}
		lease, err := s.homes.ConversationLifecycle().Acquire(ctx, string(target.ConversationID))
		if err != nil {
			return wake, err
		}
		defer lease.Release()
		if known, err = s.dagNoticeKnown(target.ConversationID, id); err != nil || known {
			wake.WorkOriginID = id
			return wake, err
		}

		identity := seam.WorkProducerIdentity{Kind: dagHoldWakeProducer, ResourceID: id,
			PrincipalID: principal, StandingAgentID: target.StandingAgentID, ConversationID: target.ConversationID}
		producer, err := s.NewWorkProducer(lifetime, identity, func(_ context.Context, _ seam.WorkProducerIdentity, _ int64) error {
			return checkAgentMain(target.StandingAgentID, target.ConversationID)
		})
		if err != nil {
			return wake, err
		}
		out, err := s.AdmitInboxWake(ctx, producer, seam.WakeCreateCommand{CommandID: id, ProducerRevision: 1,
			Source: target, Destination: target, ExpectedConfigRevision: revision, Input: input,
			InboxOrigin: seam.InboxOriginDAGHold, InboxSourceRef: dagNoticeSource(hold), InboxDAGHold: &hold})
		if out.Destination.ConversationID == "" {
			out.Destination = target
		}
		return out, err
	}
	wake, err := admit()
	log := dagHoldLog(s.log, hold, wake.Destination.ConversationID, wake.WorkOriginID)
	if err != nil {
		log.Warn("DAG hold inbox refused", "submitter_conversation_id", submitter.ConversationID,
			"standing_agent_id", submitter.StandingAgentID, "cause", admissionErrorCause(err), "error", err.Error(),
			"effect", "the run still owes this notice; the next pass tries again while its cause is true")
		return err
	}
	if known {
		log.Info("DAG hold inbox already has this notice", "cause", "admitted_before", "effect", "no second notice")
		return nil
	}
	log.Info("DAG hold inbox enqueued", "cause", hold.Kind)
	return nil
}

// dagNoticeKnown reports whether a notice was already queued or delivered, in
// this process or an earlier one. The caller holds the conversation's lease.
func (s *Store) dagNoticeKnown(conversation, id seam.OpaqueID) (bool, error) {
	f := s.flight()
	f.mu.Lock()
	known := f.wakes[id] != nil || f.inbox[id] != nil
	f.mu.Unlock()
	if known {
		return true, nil
	}
	err := s.checkRetainedInboxIdentity(conversation, id)
	if err != nil && admissionErrorCause(err) == "inbox_item_identity_conflict" {
		return true, nil
	}
	return false, err
}

func dagNoticeSource(hold seam.InboxDAGHold) string {
	if hold.IsHold() {
		return "DAG hold notice"
	}
	return "DAG run notice"
}

// dagNoticeUnread tells the Jobs authority that Main moved away from a notice
// before it was read, so the run owes it to the new Main. False leaves the
// item pending: it is settled only once the run holds that debt again.
func (s *Store) dagNoticeUnread(ctx context.Context, item seam.InboxItem) bool {
	if item.DAGHold == nil || s.dagNoticeLost == nil {
		return true
	}
	if err := s.dagNoticeLost(ctx, item.ItemID, *item.DAGHold); err != nil {
		dagHoldLog(s.log, *item.DAGHold, item.ConversationID, item.ItemID).Warn("DAG hold notice not handed back to its run",
			"cause", admissionErrorCause(err), "error", err.Error(), "effect", "the notice stays pending here; the next gather tries again")
		return false
	}
	return true
}

func dagHoldLog(log *slog.Logger, hold seam.InboxDAGHold, conversation, item seam.OpaqueID) *slog.Logger {
	return log.With("module", "dag", "receipt", true, "run_id", hold.RunID, "task_id", hold.TaskID, "attempt_id", hold.AttemptID,
		"kind", hold.Kind, "hold_id", hold.HoldID, "generation", hold.Generation, "conversation_id", conversation, "item_id", item)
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
