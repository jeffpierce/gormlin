package conversation

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// AdmitInboxWake joins immutable source provenance and common inbox admission.
// It performs no provider work. A schedule's run is tried again when an
// admission failed, so its repeat returns the wake already queued for it.
func (s *Store) AdmitInboxWake(ctx context.Context, producer *WorkProducer, input seam.WakeCreateCommand) (seam.WakeAdmission, error) {
	var wake seam.WakeAdmission
	if s == nil {
		return wake, admissionProtocol("store_unavailable", "The wake admission store is unavailable.")
	}
	if err := producer.validFor(s); err != nil {
		return wake, err
	}
	if input.InboxOrigin == "goal" {
		return wake, admissionProtocol("goal_inbox_binding", "Goal continuation requires its goal binding.")
	}
	cmd, err := canonicalizeWakeCommand(input)
	if err != nil {
		return wake, err
	}
	if producer.identity.Kind == heartbeatOccurrenceProducer {
		if queued, found, err := s.queuedHeartbeatWake(ctx, producer, cmd); found || err != nil {
			return queued, err
		}
	}
	return s.admitWake(ctx, producer, cmd)
}

// heartbeatOccurrenceProducer is the producer kind of one run of a schedule.
const heartbeatOccurrenceProducer = "heartbeat.occurrence"

// queuedHeartbeatWake finds the wake an earlier admission of the same run
// queued, although its caller saw that admission fail or its process ended
// before it recorded the queueing. What the inbox queue log holds is put back
// first; while it cannot be read, whether the run is in it is unknown, so
// nothing is queued and the caller tries again.
func (s *Store) queuedHeartbeatWake(ctx context.Context, producer *WorkProducer, cmd seam.WakeCreateCommand) (seam.WakeAdmission, bool, error) {
	var unread *InboxQueueReadError
	if err := s.RestoreDurableInbox(ctx); errors.As(err, &unread) {
		return seam.WakeAdmission{}, false, err
	} else if ctx.Err() != nil {
		return seam.WakeAdmission{}, false, ctx.Err()
	} else if err != nil {
		// Its wakes are back; only job results in it wait for their own retry.
		s.log.Debug("conversation.wake.repeat_check_partial", "module", "conversation", "command_id", cmd.CommandID, "cause", err.Error())
	}
	f := s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, old := range f.wakes {
		if old.admission.Producer == producer.identity && old.command.CommandID == cmd.CommandID {
			s.log.Info("conversation.wake.repeat_returned", "module", "conversation", "receipt", true, "command_id", cmd.CommandID,
				"work_origin_id", old.admission.WorkOriginID, "conversation_id", cmd.Destination.ConversationID,
				"effect", "this run is already in the inbox; it was not queued again")
			return old.admission, true, nil
		}
	}
	return seam.WakeAdmission{}, false, nil
}
