package heartbeatruntime

import (
	"context"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/heartbeat"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	// qualifyTimeout bounds each of a run's checks before it is queued.
	qualifyTimeout = 900 * time.Millisecond
	// admissionTimeout is the inbox admission's own: right after a start the
	// host is still loading, and the checks before it can be slow too.
	admissionTimeout = 5 * time.Second
	// queueWindow is how long after its claim a run is still tried.
	queueWindow = 15 * time.Minute
)

// claimSchedule settles the schedule's last run from its result, or goes on
// queueing it, then claims a due run and queues its wake. Every step is a
// separate in-process call; a claimed run that could not be queued stays
// pending and is tried again, or ends with its cause.
func (s *Service) claimSchedule(schedule seam.HeartbeatSchedule, now time.Time) {
	unlock, err := s.own(s.Lifetime)
	if err != nil {
		return
	}
	defer unlock()
	if schedule.LastOccurrenceID != "" {
		last, err := s.Store.ReadOccurrence(s.Lifetime, schedule.PrincipalID, schedule.LastOccurrenceID)
		if err == nil && last.State == seam.HeartbeatOccurrencePending && last.Resolution == "" {
			s.resumeQueueing(schedule, last, now)
			return
		}
		if err == nil {
			s.reconcile(last)
		}
	}
	// A zero NextDueAt is a trigger schedule nothing has fired: not due.
	if !schedule.Enabled || schedule.NextDueAt.IsZero() || schedule.NextDueAt.After(now) {
		return
	}
	revision, destination, block, err := s.qualify(schedule)
	if err != nil {
		s.notes.Fail(s.Logger, slog.LevelWarn, "master:"+string(schedule.ScheduleID), err.Error(), "heartbeat.master_read_failed", "module", "heartbeat", "schedule_id", schedule.ScheduleID, "effect", "due occurrence not claimed; retried on a backoff", "cause", err.Error())
		s.retryLater()
		return
	}
	s.notes.Recover(s.Logger, "master:"+string(schedule.ScheduleID), "heartbeat.master_read_recovered", "module", "heartbeat", "schedule_id", schedule.ScheduleID)
	claim := seam.HeartbeatScheduleClaim{CommandID: heartbeat.StableClaimCommandID(schedule.ScheduleID, schedule.Revision, schedule.LastDueSequence+1), ScheduleID: schedule.ScheduleID, ExpectedRevision: schedule.Revision, Now: now, CurrentDestination: destination, CurrentBinding: seam.WorkBindingIntent{}, QualifiedConfigRevision: revision}
	if block != nil && block.final {
		claim.QualificationCause = block.text()
	}
	result, err := s.Store.ClaimDue(s.Lifetime, schedule.PrincipalID, claim)
	if err != nil {
		s.logHold(schedule, "claim_failed", err)
		return
	}
	s.notes.Recover(s.Logger, "hold:"+string(schedule.ScheduleID), "heartbeat.runtime_hold_recovered", "module", "heartbeat", "schedule_id", schedule.ScheduleID)
	if !result.Claimed || result.Occurrence == nil || heartbeat.RunEnded(*result.Occurrence) {
		return
	}
	s.queueRun(*result.Occurrence, now, block)
}

// qualify reads the live configuration and checks the schedule's agent and
// conversation. err is a configuration that could not be read at all.
func (s *Service) qualify(schedule seam.HeartbeatSchedule) (uint64, seam.ConversationCoordinate, *queueBlock, error) {
	ctx, cancel := context.WithTimeout(s.Lifetime, qualifyTimeout)
	defer cancel()
	revision, err := s.currentRevision(ctx)
	if err != nil {
		return 0, schedule.Destination, nil, err
	}
	prepared, prepareErr := s.Configuration.PrepareStandingAgent(ctx, revision, schedule.StandingAgentID)
	// A slow Palace read must not consume the conversation check's time.
	check, done := context.WithTimeout(s.Lifetime, qualifyTimeout)
	defer done()
	destination, block := s.qualifyDue(check, schedule, prepared, prepareErr)
	return revision, destination, block, nil
}

// resumeQueueing goes on with a run that was claimed and not queued, in this
// process or before a restart, in what is left of its window.
func (s *Service) resumeQueueing(schedule seam.HeartbeatSchedule, o seam.HeartbeatOccurrence, now time.Time) {
	paused := !schedule.Enabled || o.HoldReason == heartbeat.PausedBeforeQueue
	expired := !now.Before(o.CreatedAt.Add(queueWindow))
	// A rebuilt claim has no in-process failure note. Check the saved inbox
	// before qualification or any decision that would end an unqueued run.
	if (paused || expired || o.HoldReason == "") && s.recoverWake(o, now) {
		return
	}
	if paused {
		s.endUnqueued(o, heartbeat.PausedBeforeQueue)
		return
	}
	if expired {
		cause := o.HoldReason
		if cause == "" {
			cause = "not_queued_before_restart"
		}
		s.endUnqueued(o, cause)
		return
	}
	_, _, block, err := s.qualify(schedule)
	switch {
	case err != nil:
		block = &queueBlock{cause: "configuration_unavailable", err: err}
	case block == nil && (schedule.Destination.ConversationID != o.Destination.ConversationID || schedule.StandingAgentID != o.Destination.StandingAgentID):
		block = &queueBlock{cause: "destination_changed", final: true}
	}
	s.queueRun(o, now, block)
}

// queueRun queues the run's wake unless block already says why it cannot be.
func (s *Service) queueRun(o seam.HeartbeatOccurrence, now time.Time, block *queueBlock) {
	if block == nil {
		block = s.admitRun(o)
	}
	key := "queue:" + string(o.OccurrenceID)
	if block == nil {
		s.notes.Recover(s.Logger, key, "heartbeat.queue_recovered", "module", "heartbeat", "schedule_id", o.ScheduleID, "occurrence_id", o.OccurrenceID)
		return
	}
	if block.final {
		s.endUnqueued(o, block.text())
		return
	}
	s.retryLater()
	until := o.CreatedAt.Add(queueWindow)
	s.notes.Fail(s.Logger, slog.LevelInfo, key, block.text(), "heartbeat.queue_failed", "module", "heartbeat", "schedule_id", o.ScheduleID, "occurrence_id", o.OccurrenceID,
		"cause", block.text(), "will_retry", true, "retry_until", until, "time_left", until.Sub(now), "effect", "the run is claimed and not queued yet; tried again on a backoff")
	if err := s.Store.NoteQueueFailure(o.PrincipalID, o.OccurrenceID, block.text()); err != nil {
		s.Logger.Warn("heartbeat.queue_cause_not_kept", "module", "heartbeat", "occurrence_id", o.OccurrenceID, "cause", err.Error(), "effect", "the run's end cannot name this failure")
	}
}

// admitRun puts the run's wake in its conversation's inbox and records it. The
// wake's command is the occurrence id, so a repeat after an admission that
// failed late finds the wake already queued instead of queueing a second one.
func (s *Service) admitRun(o seam.HeartbeatOccurrence) *queueBlock {
	producer, err := s.occurrenceProducer(s.Lifetime, o)
	if err != nil {
		return &queueBlock{cause: "producer_unavailable", err: err}
	}
	wake := seam.WakeCreateCommand{CommandID: o.OccurrenceID, ProducerRevision: 1, Source: o.Destination, Destination: o.Destination, Binding: o.Binding, RouteModel: o.RouteModel, ExpectedConfigRevision: o.QualifiedConfigRevision, Input: o.Prompt,
		InboxOrigin: "wake", InboxSourceRef: heartbeatInboxSourceRef(o)}
	ctx, cancel := context.WithTimeout(s.Lifetime, admissionTimeout)
	defer cancel()
	admission, err := s.admitWake(ctx, producer, wake)
	if err != nil {
		return &queueBlock{cause: "wake_admission_failed", err: err, final: admissionFinal(err)}
	}
	return s.attachRun(ctx, o, admission.WorkOriginID)
}

// recoverWake returns false only when the inbox confirms no admission.
func (s *Service) recoverWake(o seam.HeartbeatOccurrence, now time.Time) bool {
	ctx, cancel := context.WithTimeout(s.Lifetime, admissionTimeout)
	defer cancel()
	p, err := s.occurrenceProducer(s.Lifetime, o)
	if err != nil {
		s.resultUnread(o, err)
		return true
	}
	id, taken, err := s.Conversations.FindHeartbeatWake(ctx, p, heartbeatInboxSourceRef(o))
	if err != nil {
		s.resultUnread(o, err)
		return true
	}
	if id == "" {
		return false
	}
	if block := s.attachRun(ctx, o, id); block != nil {
		s.queueRun(o, now, block)
		return true
	}
	s.notes.Clear("queue:" + string(o.OccurrenceID))
	if taken != nil {
		o.WakeOriginID = id
		end, ended := wakeEnd(*taken, nil)
		if !ended {
			end = seam.HeartbeatOccurrenceResolution{Resolution: seam.HeartbeatResolutionInterrupted, HoldReason: heartbeat.RestartHoldReason}
		}
		s.resolveRun(ctx, o, end)
	}
	return true
}

func (s *Service) attachRun(ctx context.Context, o seam.HeartbeatOccurrence, id seam.OpaqueID) *queueBlock {
	attached, err := s.Store.AttachOccurrence(ctx, o.PrincipalID, o.OccurrenceID, id)
	if err != nil && attached.WakeOriginID != id {
		return &queueBlock{cause: "occurrence_attach_failed", err: err}
	}
	if err != nil {
		// Queued and recorded here; only the save is behind (RetryPendingSave).
		s.retryLater()
		s.Logger.Warn("heartbeat.queueing_not_saved", "module", "heartbeat", "schedule_id", o.ScheduleID, "occurrence_id", o.OccurrenceID, "cause", err.Error(), "effect", "the run is queued; its saved record is written again on a backoff")
	}
	s.Logger.Info("heartbeat.inbox_queued", "module", "heartbeat", "schedule_id", o.ScheduleID, "occurrence_id", o.OccurrenceID, "work_origin_id", id, "inbox_item_id", id, "conversation_id", o.Destination.ConversationID)
	return nil
}

func (s *Service) logHold(schedule seam.HeartbeatSchedule, cause string, err error) {
	s.retryLater()
	if s.Logger == nil {
		return
	}
	s.notes.Fail(s.Logger, slog.LevelWarn, "hold:"+string(schedule.ScheduleID), cause, "heartbeat.runtime_hold", "module", "heartbeat", "schedule_id", schedule.ScheduleID, "error", err.Error(), "effect", "due occurrence not claimed; retried on a backoff", "cause", cause)
}

// endUnqueued ends a run as held, or cancelled by Pause. The store logs the end.
func (s *Service) endUnqueued(o seam.HeartbeatOccurrence, cause string) {
	s.notes.Clear("queue:" + string(o.OccurrenceID))
	cmd := seam.HeartbeatOccurrenceResolution{CommandID: resolutionCommandID(o, "unqueued"), OccurrenceID: o.OccurrenceID, Resolution: seam.HeartbeatResolutionHeld, ReferenceID: o.OccurrenceID, HoldReason: cause}
	if cause == heartbeat.PausedBeforeQueue {
		cmd.Resolution = seam.HeartbeatResolutionCancelled
	}
	if _, err := s.Store.ResolveOccurrence(s.Lifetime, o.PrincipalID, cmd); err != nil {
		s.retryLater()
		s.Logger.Warn("heartbeat.occurrence_hold_failed", "module", "heartbeat", "schedule_id", o.ScheduleID, "occurrence_id", o.OccurrenceID, "cause", cause, "hold_error", err.Error(), "effect", "the run is not ended yet; reconsidered on a backoff")
	}
}
