package conversation

import (
	"context"
	"reflect"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Goal binding and inbox publication use separate durable records. Serialize only
// hooked wake admissions so an exact retry cannot bind a second inbox item.
var wakeHookAdmissionMu sync.Mutex

// wakeRecord is one admitted wake in process. The wake's delivery state is
// its inbox item's state; there is no second queue.
type wakeRecord struct {
	admission             seam.WakeAdmission
	command               seam.WakeCreateCommand
	queueSequence         int64
	stop                  *seam.WakeStopReceipt
	stopping              *wakeStopWrite
	mergeQualifier        MergeWakeQualifier
	mergeFollowSuccessors bool
}

func (s *Store) AdmitWake(ctx context.Context, producer *WorkProducer, input seam.WakeCreateCommand, hooks ...WakeAdmissionCommitHook) (out seam.WakeAdmission, err error) {
	ctx, flushNotifications := stateNotificationScope(ctx)
	defer flushNotifications()
	defer func() {
		if err != nil && s != nil && s.log != nil {
			refusalLog(s.log, err, "conversation: wake admission refused", "module", "conversation", "command_id", safeLogID(input.CommandID),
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
		return out, admissionProtocol("goal_inbox_binding", "Goal continuation requires its goal binding.")
	}
	cmd, err := canonicalizeWakeCommand(input)
	if err != nil {
		return out, err
	}
	if err = producer.lifetime.Err(); err != nil {
		return out, producerUnavailable("producer_capability_ended")
	}
	if len(hooks) == 1 && hooks[0] != nil {
		out, err = s.admitWakeWithHook(ctx, producer, cmd, hooks[0])
	} else {
		out, err = s.admitWake(ctx, producer, cmd)
	}
	if err != nil {
		return out, err
	}
	f := s.flight()
	f.mu.Lock()
	queueDepth := len(f.pendingOrdered(cmd.Destination.ConversationID, false))
	f.mu.Unlock()
	s.log.Info("conversation: wake admission committed", "module", "conversation", "receipt", true, "work_origin_id", out.WorkOriginID,
		"operation_id", out.OperationID, "conversation_id", out.Destination.ConversationID, "wake_sequence", out.WakeSequence,
		"frame_id", out.Frame.FrameID, "frame_sequence", out.Frame.ConversationSequence, "trace_id", out.TraceID,
		"config_revision", out.ConfigRevision, "queue_depth", queueDepth)
	return out, nil
}

// admitWakeWithHook keeps the item, frame and receipt private until the host
// has saved its binding. After the hook succeeds, finish publication under
// the host's ownership even if the caller's context or producer ends.
func (s *Store) admitWakeWithHook(ctx context.Context, producer *WorkProducer, cmd seam.WakeCreateCommand, hook WakeAdmissionCommitHook) (seam.WakeAdmission, error) {
	ctx, flushNotifications := stateNotificationScope(ctx)
	defer flushNotifications()
	waitStarted := time.Now()
	wakeHookAdmissionMu.Lock()
	defer wakeHookAdmissionMu.Unlock()
	s.log.Debug("conversation.wake.binding_admission_start", "module", "conversation", "command_id", cmd.CommandID,
		"conversation_id", cmd.Destination.ConversationID, "config_revision", cmd.ExpectedConfigRevision, "queue_wait", time.Since(waitStarted))
	f := s.flight()
	f.mu.Lock()
	for _, old := range f.wakes {
		if old.admission.Producer == producer.identity && old.command.CommandID == cmd.CommandID {
			if !reflect.DeepEqual(old.command, cmd) {
				f.mu.Unlock()
				return seam.WakeAdmission{}, admissionConflict("wake_command_changed", "The wake command was already used with different content.")
			}
			out := old.admission
			f.mu.Unlock()
			return out, nil
		}
	}
	f.mu.Unlock()
	// A rollover that finished its pending-item move before this admission
	// cannot move an item published afterwards. Re-resolve at the goal owner
	// before binding; if rollover commits later, its move shares this lock.
	rollover, err := s.ReadContextSuccessor(ctx, cmd.Destination.ConversationID)
	if err != nil {
		return seam.WakeAdmission{}, err
	}
	if rollover.CommandID != "" && rollover.Phase == "committed" {
		s.log.Info("conversation.wake.successor_refresh", "module", "conversation", "command_id", cmd.CommandID,
			"conversation_id", cmd.Destination.ConversationID, "rollover_command_id", rollover.CommandID, "effect", "resolve the committed successor before binding")
		return seam.WakeAdmission{}, generationStale("wake_successor_committed")
	}
	var retained seam.WakeAdmission
	var retainedPublished bool
	if cmd.InboxOrigin == "goal" {
		target := seam.GoalTarget{StandingAgentID: cmd.Destination.StandingAgentID, Original: cmd.Destination, Current: cmd.Destination, ChainState: "current"}
		observation, fact, inspectErr := s.inspectGoalWake(ctx, target, seam.OpaqueID(cmd.InboxSourceRef), cmd.CommandID, "")
		if inspectErr != nil {
			return retained, inspectErr
		}
		if fact != nil && !reflect.DeepEqual(*fact.Command, cmd) {
			return retained, admissionConflict("wake_command_changed", "The wake command was already used with different content.")
		}
		if observation.State == "claimed" {
			return retained, admissionConflict("wake_claim_uncertain", "This wake was claimed; inspect its delivery before retrying.")
		}
		if observation.State == "settled" {
			return retained, admissionConflict("wake_already_settled", "This wake was withdrawn or changed; its original command cannot be replayed.")
		}
		if observation.State == "safe" {
			retained = observation.Wake
			retainedPublished = observation.Published
		}
	}
	out, frame, err := s.prepareWakeIdentity(ctx, producer, cmd, false, retained)
	if err != nil {
		return out, err
	}
	coordinate, err := readCoordinate(ctx, out.Destination.ConversationID)
	if err != nil {
		return out, err
	}
	item, err := prepareWakeInbox(producer.identity, cmd, out, coordinate)
	if err != nil {
		return out, err
	}
	if err = ctx.Err(); err != nil {
		return out, err
	}
	if err = producer.validFor(s); err != nil {
		return out, err
	}
	queueSequence, finishVisibility, err := s.reserveWakeVisibility(ctx, cmd.Destination.ConversationID)
	if err != nil {
		return out, err
	}
	defer finishVisibility()
	if cmd.InboxOrigin == "goal" && retained.WorkOriginID == "" {
		if err = s.appendGoalWakeFact(ctx, cmd.Destination.ConversationID, goalWakeFact{Phase: "prepared", GoalID: seam.OpaqueID(cmd.InboxSourceRef),
			CommandID: cmd.CommandID, ItemID: out.WorkOriginID, Wake: &out, Command: &cmd}); err != nil {
			return out, err
		}
	}
	if err = hook(ctx, out); err != nil {
		s.log.Info("conversation.wake.binding_refused", "module", "conversation", "command_id", cmd.CommandID, "work_origin_id", out.WorkOriginID,
			"conversation_id", cmd.Destination.ConversationID, "cause_type", admissionErrorCause(err), "effect", "wake remains unpublished")
		return out, err
	}
	s.log.Debug("conversation.wake.binding_saved", "module", "conversation", "command_id", cmd.CommandID, "work_origin_id", out.WorkOriginID,
		"operation_id", out.OperationID, "conversation_id", cmd.Destination.ConversationID, "config_revision", cmd.ExpectedConfigRevision)
	// This is an already validated, newly minted process-local frame. The
	// append's only possible collision is resolved as exact frame replay.
	if retainedPublished {
		// The exact prior receipt refers to its original process's frame. Do
		// not fabricate a frame with a different sequence under that receipt.
		registerWorkOrigin(out.WorkOriginID, producer.identity, cmd.ProducerRevision, dispatchOrigin{kind: wakeActionDiscriminator,
			operationID: out.OperationID, target: cmd.Destination, binding: cmd.Binding, routeModel: cmd.RouteModel, input: cmd.Input})
	} else {
		out, err = s.publishWakeFrame(context.WithoutCancel(ctx), producer, cmd, out, frame)
		if err != nil {
			s.log.Error("conversation.wake.bound_publication_failed", "module", "conversation", "work_origin_id", out.WorkOriginID, "command_id", cmd.CommandID, "cause", err.Error(), "effect", "binding saved but wake was not published")
			return out, err
		}
		if cmd.InboxOrigin == "goal" {
			if err = s.recordGoalWakePublication(context.WithoutCancel(ctx), seam.OpaqueID(cmd.InboxSourceRef), out); err != nil {
				return out, err
			}
		}
	}
	f.mu.Lock()
	replay, guardErr := wakePublicationReplay(f, out, cmd)
	if guardErr != nil {
		f.mu.Unlock()
		s.log.Error("conversation.wake.bound_publication_conflict", "module", "conversation", "work_origin_id", out.WorkOriginID, "command_id", cmd.CommandID,
			"cause", guardErr.Error(), "effect", "binding saved; check which operation owns the saved binding before retrying")
		return out, guardErr
	}
	if replay {
		f.mu.Unlock()
		return out, nil
	}
	if err = s.persistWakeInboxLocked(context.WithoutCancel(ctx), f, item, out, cmd, cmd.InboxOrigin == "goal"); err != nil {
		f.mu.Unlock()
		return out, err
	}
	s.publishWakeInbox(ctx, f, producer.identity, cmd, out, item)
	f.wakes[out.WorkOriginID] = &wakeRecord{admission: out, command: cmd, queueSequence: queueSequence}
	f.mu.Unlock()
	return out, nil
}

func validateProducerWake(ctx context.Context, identity seam.WorkProducerIdentity, cmd seam.WakeCreateCommand) error {
	if err := validateProducerWakeSource(ctx, identity, cmd); err != nil {
		return err
	}
	if cmd.Destination.ConversationID != cmd.Source.ConversationID || cmd.Destination.StandingAgentID != cmd.Source.StandingAgentID {
		return generationStale("wake_coordinate_stale")
	}
	return nil
}

func validateProducerWakeSource(ctx context.Context, identity seam.WorkProducerIdentity, cmd seam.WakeCreateCommand) error {
	current, err := readCoordinate(ctx, identity.ConversationID)
	if err != nil {
		return err
	}
	if identity.StandingAgentID != current.StandingAgentID || cmd.Source.StandingAgentID != current.StandingAgentID || cmd.Source.ConversationID != identity.ConversationID {
		return generationStale("wake_coordinate_stale")
	}
	return nil
}
