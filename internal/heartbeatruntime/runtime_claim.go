package heartbeatruntime

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/heartbeat"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// tickSchedule claims one due schedule and queues its wake. Every step is a
// separate in-process call; a failure after the claim holds the occurrence with
// its cause, so nothing is half-done and invisible.
func (s *Service) tickSchedule(schedule seam.HeartbeatSchedule, now time.Time) {
	if schedule.LastOccurrenceID != "" && s.reconcile(schedule) {
		return
	}
	if !schedule.Enabled || schedule.NextDueAt.After(now) {
		return
	}
	ctx, cancel := context.WithTimeout(s.Lifetime, 900*time.Millisecond)
	snapshot, err := s.Configuration.Read(ctx)
	if err != nil {
		cancel()
		s.Logger.Warn("heartbeat.master_read_failed", "module", "heartbeat", "schedule_id", schedule.ScheduleID, "cause", err.Error())
		return
	}
	if !snapshot.Config.CronSchedulerEnabled() {
		cancel()
		s.noteSchedulerOff(schedule, snapshot.Revision, now)
		return
	}
	s.noteSchedulerOn(schedule, now)
	prepared, prepareErr := s.Configuration.PrepareStandingAgent(ctx, snapshot.Revision, schedule.StandingAgentID)
	cancel()
	// A slow Palace read must not consume the claim's whole budget. Even when
	// preparation fails, claim the due occurrence as held with its cause.
	ctx, cancel = context.WithTimeout(s.Lifetime, 900*time.Millisecond)
	defer cancel()
	if err = s.Conversations.ValidateEndpointTx(ctx, nil, s.Endpoint); err != nil {
		s.logHold(schedule, "endpoint_unavailable", err)
		return
	}
	// A config write between preparation and the claim is a transient race.
	// Leave the due schedule untouched; the next scheduler tick prepares again.
	if liveRevision, revisionErr := s.currentRevision(ctx); revisionErr == nil && liveRevision != snapshot.Revision {
		s.Logger.Info("heartbeat.qualification_retry", "module", "heartbeat", "schedule_id", schedule.ScheduleID,
			"prepared_config_revision", snapshot.Revision, "current_config_revision", liveRevision)
		return
	}
	qualified, destination, route, cause := s.qualifyDue(ctx, schedule, snapshot.Revision, prepared, prepareErr)
	claim := seam.HeartbeatScheduleClaim{CommandID: heartbeat.StableClaimCommandID(schedule.ScheduleID, schedule.Revision, schedule.LastDueSequence+1), ScheduleID: schedule.ScheduleID, ExpectedRevision: schedule.Revision, Now: now, CurrentDestination: destination, CurrentBinding: seam.WorkBindingIntent{}, CurrentRouteModel: route, QualifiedConfigRevision: qualified, QualificationCause: cause}
	result, _, err := s.Store.ClaimDueTx(ctx, nil, schedule.PrincipalID, claim)
	if err != nil {
		s.logHold(schedule, "claim_failed", err)
		return
	}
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
	admission, err := s.Conversations.AdmitInboxWakeTx(ctx, nil, producer, wake)
	if err != nil {
		s.holdClaim(ctx, o, "wake_admission_failed", err)
		return
	}
	if _, err = s.Store.AttachOccurrenceTx(ctx, nil, schedule.PrincipalID, o.OccurrenceID, admission.WorkOriginID); err != nil {
		s.holdClaim(ctx, o, "occurrence_attach_failed", err)
		return
	}
	s.Logger.Info("heartbeat.inbox_queued", "module", "heartbeat", "schedule_id", schedule.ScheduleID, "occurrence_id", o.OccurrenceID, "work_origin_id", admission.WorkOriginID, "inbox_item_id", admission.WorkOriginID, "conversation_id", o.Destination.ConversationID)
}

func (s *Service) logHold(schedule seam.HeartbeatSchedule, cause string, err error) {
	if s.Logger == nil {
		return
	}
	s.Logger.Warn("heartbeat.runtime_hold", "module", "heartbeat", "schedule_id", schedule.ScheduleID, "cause", cause, "error", err.Error())
}

func (s *Service) holdClaim(ctx context.Context, occurrence seam.HeartbeatOccurrence, cause string, causeErr error) {
	cmd := seam.HeartbeatOccurrenceResolution{CommandID: resolutionCommandID(occurrence, seam.OpaqueID(cause)), OccurrenceID: occurrence.OccurrenceID, ExpectedResolutionRevision: occurrence.ResolutionRevision, Resolution: seam.HeartbeatResolutionHeld, ReferenceID: occurrence.OccurrenceID, HoldReason: cause}
	if _, _, err := s.Store.ResolveOccurrenceTx(ctx, nil, occurrence.PrincipalID, cmd); err == nil {
		s.Logger.Warn("heartbeat.occurrence_held", "module", "heartbeat", "occurrence_id", occurrence.OccurrenceID, "cause", cause, "error", causeErr.Error())
	} else {
		s.Logger.Warn("heartbeat.occurrence_hold_failed", "module", "heartbeat", "occurrence_id", occurrence.OccurrenceID, "cause", cause, "error", causeErr.Error(), "hold_error", err.Error())
	}
}
