package heartbeatruntime

import (
	"context"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/heartbeat"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// claimSchedule claims one due schedule and queues its wake. Every step is a
// separate in-process call; a failure after the claim holds the occurrence with
// its cause, so nothing is half-done and invisible.
func (s *Service) claimSchedule(schedule seam.HeartbeatSchedule, now time.Time) {
	unlock, err := s.own(s.Lifetime)
	if err != nil {
		return
	}
	defer unlock()
	if schedule.LastOccurrenceID != "" && s.reconcile(schedule) {
		return
	}
	// A zero NextDueAt is a trigger schedule nothing has fired: not due.
	if !schedule.Enabled || schedule.NextDueAt.IsZero() || schedule.NextDueAt.After(now) {
		return
	}
	ctx, cancel := context.WithTimeout(s.Lifetime, 900*time.Millisecond)
	snapshot, err := s.Configuration.Read(ctx)
	if err != nil {
		cancel()
		s.retryLater()
		s.notes.Fail(s.Logger, slog.LevelWarn, "master:"+string(schedule.ScheduleID), err.Error(), "heartbeat.master_read_failed", "module", "heartbeat", "schedule_id", schedule.ScheduleID, "effect", "due occurrence not claimed; retried on a backoff", "cause", err.Error())
		return
	}
	s.notes.Recover(s.Logger, "master:"+string(schedule.ScheduleID), "heartbeat.master_read_recovered", "module", "heartbeat", "schedule_id", schedule.ScheduleID)
	prepared, prepareErr := s.Configuration.PrepareStandingAgent(ctx, snapshot.Revision, schedule.StandingAgentID)
	cancel()
	// A slow Palace read must not consume the claim's whole budget. Even when
	// preparation fails, claim the due occurrence as held with its cause.
	ctx, cancel = context.WithTimeout(s.Lifetime, 900*time.Millisecond)
	defer cancel()
	qualified, destination, route, cause := s.qualifyDue(ctx, schedule, snapshot.Revision, prepared, prepareErr)
	claim := seam.HeartbeatScheduleClaim{CommandID: heartbeat.StableClaimCommandID(schedule.ScheduleID, schedule.Revision, schedule.LastDueSequence+1), ScheduleID: schedule.ScheduleID, ExpectedRevision: schedule.Revision, Now: now, CurrentDestination: destination, CurrentBinding: seam.WorkBindingIntent{}, CurrentRouteModel: route, QualifiedConfigRevision: qualified, QualificationCause: cause}
	result, err := s.Store.ClaimDue(ctx, schedule.PrincipalID, claim)
	if err != nil {
		s.logHold(schedule, "claim_failed", err)
		return
	}
	s.notes.Recover(s.Logger, "hold:"+string(schedule.ScheduleID), "heartbeat.runtime_hold_recovered", "module", "heartbeat", "schedule_id", schedule.ScheduleID)
	if !result.Claimed || result.Occurrence == nil || result.Occurrence.State == seam.HeartbeatOccurrenceHeld {
		return
	}
	o := *result.Occurrence
	producer, err := s.occurrenceProducer(s.Lifetime, o)
	if err != nil {
		s.holdClaim(ctx, o, "producer_unavailable", err)
		return
	}
	wake := seam.WakeCreateCommand{CommandID: o.OccurrenceID, ProducerRevision: 1, Source: o.Destination, Destination: o.Destination, Binding: o.Binding, RouteModel: o.RouteModel, ExpectedConfigRevision: o.QualifiedConfigRevision, Input: o.Prompt,
		InboxOrigin: "wake", InboxSourceRef: heartbeatInboxSourceRef(o)}
	admission, err := s.Conversations.AdmitInboxWake(ctx, producer, wake)
	if err != nil {
		s.holdClaim(ctx, o, "wake_admission_failed", err)
		return
	}
	if _, err = s.Store.AttachOccurrence(ctx, schedule.PrincipalID, o.OccurrenceID, admission.WorkOriginID); err != nil {
		s.holdClaim(ctx, o, "occurrence_attach_failed", err)
		return
	}
	s.Logger.Info("heartbeat.inbox_queued", "module", "heartbeat", "schedule_id", schedule.ScheduleID, "occurrence_id", o.OccurrenceID, "work_origin_id", admission.WorkOriginID, "inbox_item_id", admission.WorkOriginID, "conversation_id", o.Destination.ConversationID)
}

func (s *Service) logHold(schedule seam.HeartbeatSchedule, cause string, err error) {
	s.retryLater()
	if s.Logger == nil {
		return
	}
	s.notes.Fail(s.Logger, slog.LevelWarn, "hold:"+string(schedule.ScheduleID), cause, "heartbeat.runtime_hold", "module", "heartbeat", "schedule_id", schedule.ScheduleID, "error", err.Error(), "effect", "due occurrence not claimed; retried on a backoff", "cause", cause)
}

func (s *Service) holdClaim(ctx context.Context, occurrence seam.HeartbeatOccurrence, cause string, causeErr error) {
	cmd := seam.HeartbeatOccurrenceResolution{CommandID: resolutionCommandID(occurrence, seam.OpaqueID(cause)), OccurrenceID: occurrence.OccurrenceID, ExpectedResolutionRevision: occurrence.ResolutionRevision, Resolution: seam.HeartbeatResolutionHeld, ReferenceID: occurrence.OccurrenceID, HoldReason: cause}
	if _, err := s.Store.ResolveOccurrence(ctx, occurrence.PrincipalID, cmd); err == nil {
		s.Logger.Warn("heartbeat.occurrence_held", "module", "heartbeat", "occurrence_id", occurrence.OccurrenceID, "cause", cause, "error", causeErr.Error(), "effect", "occurrence held until the operator releases it")
	} else {
		s.retryLater()
		s.Logger.Warn("heartbeat.occurrence_hold_failed", "module", "heartbeat", "occurrence_id", occurrence.OccurrenceID, "cause", cause, "error", causeErr.Error(), "hold_error", err.Error(), "effect", "occurrence not marked held; reconsidered on a backoff")
	}
}
