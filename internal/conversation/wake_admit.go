package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// wakeRecord is one admitted wake in process. The wake's delivery state is
// its inbox item's state; there is no second queue.
type wakeRecord struct {
	admission   seam.WakeAdmission
	command     seam.WakeCreateCommand
	producerKey string
	stop        *seam.WakeStopReceipt
}

func (s *Store) AdmitWake(ctx context.Context, producer *WorkProducer, input seam.WakeCreateCommand, hooks ...WakeAdmissionCommitHook) (out seam.WakeAdmission, err error) {
	defer func() {
		if err != nil && s != nil && s.log != nil {
			s.log.Warn("conversation: wake admission refused", "module", "conversation", "command_id", safeLogID(input.CommandID),
				"producer_revision", input.ProducerRevision, "code", admissionErrorCode(err), "cause_type", admissionErrorCause(err), "outcome", "refused")
		}
	}()
	if err = producer.validFor(s); err != nil {
		return out, err
	}
	if len(hooks) > 1 {
		return out, admissionProtocol("wake_commit_hook_count", "Wake admission accepts at most one host commit hook.")
	}
	if input.InboxOrigin == "goal" && (len(hooks) != 1 || hooks[0] == nil) {
		return out, admissionProtocol("goal_inbox_binding", "Goal continuation requires its same-transaction goal binding.")
	}
	cmd, acceptedJSON, digest, err := canonicalizeWakeCommand(input)
	if err != nil {
		return out, err
	}
	key, err := producerKey(producer.identity)
	if err != nil {
		return out, admissionProtocol("identity_digest", "The producer identity could not be recorded.")
	}
	if err = producer.lifetime.Err(); err != nil {
		return out, producerUnavailable("producer_capability_ended")
	}
	out, err = s.admitWakeTx(ctx, nil, producer, cmd, acceptedJSON, digest, key)
	if err != nil {
		return out, err
	}
	if err = producer.validFor(s); err != nil {
		s.withdrawWake(out.WorkOriginID, "producer_ended_during_admission")
		return out, err
	}
	if len(hooks) == 1 && hooks[0] != nil {
		if err = hooks[0](ctx, nil, out); err != nil {
			s.withdrawWake(out.WorkOriginID, "commit_hook_refused")
			return out, err
		}
	}
	f := s.flight()
	f.mu.Lock()
	queueDepth := len(f.pendingOrdered(cmd.Destination.ConversationID, "", false))
	f.mu.Unlock()
	s.log.Info("conversation: wake admission committed", "module", "conversation", "receipt", true, "work_origin_id", out.WorkOriginID,
		"operation_id", out.OperationID, "conversation_id", out.Destination.ConversationID, "wake_sequence", out.WakeSequence,
		"frame_id", out.Frame.FrameID, "frame_sequence", out.Frame.ConversationSequence, "trace_id", out.TraceID,
		"config_revision", out.ConfigRevision, "queue_depth", queueDepth)
	return out, nil
}

// withdrawWake removes an admitted wake whose admission did not complete.
func (s *Store) withdrawWake(id seam.OpaqueID, cause string) {
	f := s.flight()
	f.mu.Lock()
	delete(f.wakes, id)
	delete(f.inbox, id)
	f.mu.Unlock()
	s.log.Info("conversation.wake.withdrawn", "module", "conversation", "work_origin_id", id, "cause", cause)
}

func validateProducerWake(ctx context.Context, tx *ledger.WriteTx, identity seam.WorkProducerIdentity, cmd seam.WakeCreateCommand) error {
	if err := validateProducerWakeSource(ctx, tx, identity, cmd); err != nil {
		return err
	}
	if cmd.Destination.ConversationID != cmd.Source.ConversationID || cmd.Destination.StandingAgentID != cmd.Source.StandingAgentID {
		return generationStale("wake_coordinate_stale")
	}
	return nil
}

func validateProducerWakeSource(ctx context.Context, _ *ledger.WriteTx, identity seam.WorkProducerIdentity, cmd seam.WakeCreateCommand) error {
	current, err := coordinateTx(ctx, nil, identity.ConversationID)
	if err != nil {
		return err
	}
	if identity.StandingAgentID != current.StandingAgentID || cmd.Source.StandingAgentID != current.StandingAgentID || cmd.Source.ConversationID != identity.ConversationID {
		return generationStale("wake_coordinate_stale")
	}
	return nil
}
