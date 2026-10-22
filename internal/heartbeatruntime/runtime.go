package heartbeatruntime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/heartbeat"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type Service struct {
	Config
	schedulerOff schedulerOffNotes
	cancel       context.CancelFunc
	done         chan struct{}
	once         sync.Once
}

func New(ctx context.Context, cfg Config) (*Service, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if cfg.Lifetime == nil {
		cfg.Lifetime = ctx
	}
	if cfg.Ledger == nil || cfg.Store == nil || cfg.Conversations == nil || cfg.Configuration == nil || cfg.Endpoint.PrincipalID == "" {
		return nil, errors.New("heartbeat: runtime dependencies are incomplete")
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	lifetime, cancel := context.WithCancel(cfg.Lifetime)
	cfg.Lifetime = lifetime
	s := &Service{Config: cfg, cancel: cancel, done: make(chan struct{})}
	go s.loop()
	return s, nil
}

func (s *Service) Close() error {
	if s == nil {
		return nil
	}
	s.once.Do(func() { s.cancel() })
	<-s.done
	return nil
}

func (s *Service) loop() {
	defer close(s.done)
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-s.Lifetime.Done():
			return
		case now := <-ticker.C:
			s.tick(now.UTC())
		}
	}
}

func (s *Service) tick(now time.Time) {
	cursor := ""
	for page := 0; page < 2; page++ {
		ctx, cancel := context.WithTimeout(s.Lifetime, 800*time.Millisecond)
		items, err := s.Store.List(ctx, s.Endpoint.PrincipalID, cursor, 100)
		cancel()
		if err != nil {
			s.Logger.Warn("heartbeat.scan_failed", "cause", err.Error())
			return
		}
		for _, schedule := range items.Schedules {
			s.tickSchedule(schedule, now)
		}
		if !items.HasMore {
			return
		}
		cursor = items.NextCursor
	}
}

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
	// A slow Palace read must not consume the writer's whole budget. Even when
	// preparation fails, claim the due occurrence as held with its cause.
	ctx, cancel = context.WithTimeout(s.Lifetime, 900*time.Millisecond)
	defer cancel()
	tx, err := s.Ledger.BeginWrite(ctx)
	if err != nil {
		s.logHold(schedule, "writer_unavailable", err)
		return
	}
	defer tx.Rollback()
	if err = s.Conversations.ValidateEndpointTx(ctx, tx, s.Endpoint); err != nil {
		s.logHold(schedule, "endpoint_unavailable", err)
		return
	}
	// A config write between preparation and this writer is a transient race.
	// Leave the due schedule untouched; the next scheduler tick prepares again.
	if liveRevision, revisionErr := s.currentRevision(ctx, tx); revisionErr == nil && liveRevision != snapshot.Revision {
		s.Logger.Info("heartbeat.qualification_retry", "module", "heartbeat", "schedule_id", schedule.ScheduleID,
			"prepared_config_revision", snapshot.Revision, "current_config_revision", liveRevision)
		return
	}
	qualified, destination, route, cause := s.qualifyDue(ctx, tx, schedule, snapshot.Revision, prepared, prepareErr)
	claim := seam.HeartbeatScheduleClaim{CommandID: heartbeat.StableClaimCommandID(schedule.ScheduleID, schedule.Revision, schedule.LastDueSequence+1), ScheduleID: schedule.ScheduleID, ExpectedRevision: schedule.Revision, Now: now, CurrentDestination: destination, CurrentBinding: seam.WorkBindingIntent{}, CurrentRouteModel: route, QualifiedConfigRevision: qualified, QualificationCause: cause}
	result, _, err := s.Store.ClaimDueTx(ctx, tx, schedule.PrincipalID, claim)
	if err != nil {
		s.logHold(schedule, "claim_failed", err)
		return
	}
	if !result.Claimed || result.Occurrence == nil || result.Occurrence.State == seam.HeartbeatOccurrenceHeld {
		if err = tx.Commit(); err != nil {
			s.logHold(schedule, "claim_commit_failed", err)
		}
		return
	}
	o := *result.Occurrence
	if _, err = tx.Exec(ctx, `SAVEPOINT heartbeat_wake`); err != nil {
		s.logHold(schedule, "savepoint_failed", err)
		return
	}
	producer, err := s.occurrenceProducer(s.Lifetime, o)
	if err != nil {
		if !s.rollbackWake(ctx, tx) {
			return
		}
		s.holdClaim(ctx, tx, o, "producer_unavailable", err)
		return
	}
	wake := seam.WakeCreateCommand{CommandID: o.OccurrenceID, ProducerRevision: 1, Source: o.Destination, Destination: o.Destination, Binding: o.Binding, RouteModel: o.RouteModel, ExpectedConfigRevision: o.QualifiedConfigRevision, Input: o.Prompt,
		InboxOrigin: "wake", InboxSourceRef: heartbeatInboxSourceRef(o)}
	admission, err := s.Conversations.AdmitInboxWakeTx(ctx, tx, producer, wake)
	if err != nil {
		if !s.rollbackWake(ctx, tx) {
			return
		}
		s.holdClaim(ctx, tx, o, "wake_admission_failed", err)
		return
	}
	if _, err = s.Store.AttachOccurrenceTx(ctx, tx, schedule.PrincipalID, o.OccurrenceID, admission.WorkOriginID); err != nil {
		if !s.rollbackWake(ctx, tx) {
			return
		}
		s.holdClaim(ctx, tx, o, "occurrence_attach_failed", err)
		return
	}
	if _, err = tx.Exec(ctx, `RELEASE SAVEPOINT heartbeat_wake`); err != nil {
		s.logHold(schedule, "savepoint_release_failed", err)
		return
	}
	if err = tx.Commit(); err != nil {
		s.logHold(schedule, "wake_commit_failed", err)
		return
	}
	s.Logger.Info("heartbeat.inbox_queued", "module", "heartbeat", "schedule_id", schedule.ScheduleID, "occurrence_id", o.OccurrenceID, "work_origin_id", admission.WorkOriginID, "inbox_item_id", admission.WorkOriginID, "conversation_id", o.Destination.ConversationID)
}

func (s *Service) rollbackWake(ctx context.Context, tx *ledger.WriteTx) bool {
	if _, err := tx.Exec(ctx, `ROLLBACK TO SAVEPOINT heartbeat_wake`); err != nil {
		s.Logger.Error("heartbeat.wake_rollback_failed", "module", "heartbeat", "cause", err.Error())
		return false
	}
	_, err := tx.Exec(ctx, `RELEASE SAVEPOINT heartbeat_wake`)
	return err == nil
}

func (s *Service) logHold(schedule seam.HeartbeatSchedule, cause string, err error) {
	if s.Logger == nil {
		return
	}
	s.Logger.Warn("heartbeat.runtime_hold", "schedule_id", schedule.ScheduleID, "cause", cause, "error", err.Error())
}

func (s *Service) holdClaim(ctx context.Context, tx *ledger.WriteTx, occurrence seam.HeartbeatOccurrence, cause string, causeErr error) {
	cmd := seam.HeartbeatOccurrenceResolution{CommandID: resolutionCommandID(occurrence, seam.OpaqueID(cause)), OccurrenceID: occurrence.OccurrenceID, ExpectedResolutionRevision: occurrence.ResolutionRevision, Resolution: seam.HeartbeatResolutionHeld, ReferenceID: occurrence.OccurrenceID, HoldReason: cause}
	if _, _, err := s.Store.ResolveOccurrenceTx(ctx, tx, occurrence.PrincipalID, cmd); err == nil {
		if err = tx.Commit(); err == nil {
			s.Logger.Warn("heartbeat.occurrence_held", "occurrence_id", occurrence.OccurrenceID, "cause", cause)
		}
	} else {
		s.Logger.Warn("heartbeat.occurrence_hold_failed", "occurrence_id", occurrence.OccurrenceID, "cause", cause, "error", causeErr.Error(), "hold_error", err.Error())
	}
}

func (s *Service) reconcile(schedule seam.HeartbeatSchedule) bool {
	ctx, cancel := context.WithTimeout(s.Lifetime, 700*time.Millisecond)
	defer cancel()
	o, err := s.Store.ReadOccurrence(ctx, schedule.PrincipalID, schedule.LastOccurrenceID)
	if err != nil || o.WakeOriginID == "" || o.Resolution == seam.HeartbeatResolutionCompleted || o.Resolution == seam.HeartbeatResolutionOperatorReleased {
		return false
	}
	producer, _, err := s.OpenProducer(ctx, s.Lifetime, o.OccurrenceID)
	if err != nil {
		return false
	}
	observation, err := s.Conversations.ReadInboxWake(ctx, producer, o.WakeOriginID)
	if err != nil || validateHeartbeatInboxItem(o, observation) != nil || observation.Accepted == nil || observation.Accepted.State != seam.AcceptanceAccepted || observation.Result == nil {
		return false
	}
	result := observation.Result
	if result.OperationID != observation.Accepted.OperationID || result.ReceiptID != observation.Accepted.ReceiptID || result.StandingAgentID != o.Destination.StandingAgentID || result.ConversationID != o.Destination.ConversationID {
		return false
	}
	resolution, ok := heartbeatResolution(result.Outcome)
	if !ok || result.ReceiptID == "" {
		return false
	}
	if o.Resolution != "" && o.ResolutionReferenceID == result.ReceiptID {
		return true
	}
	ctx, cancel = context.WithTimeout(s.Lifetime, 900*time.Millisecond)
	defer cancel()
	tx, err := s.Ledger.BeginWrite(ctx)
	if err != nil {
		return false
	}
	defer tx.Rollback()
	cmd := seam.HeartbeatOccurrenceResolution{CommandID: resolutionCommandID(o, result.ReceiptID), OccurrenceID: o.OccurrenceID, ExpectedResolutionRevision: o.ResolutionRevision, Resolution: resolution, ReferenceID: result.ReceiptID, HoldReason: terminalCause(result)}
	if _, _, err = s.Store.ResolveOccurrenceTx(ctx, tx, o.PrincipalID, cmd); err != nil {
		return false
	}
	if err = tx.Commit(); err != nil {
		return false
	}
	s.Logger.Info("heartbeat.occurrence_resolved", "module", "heartbeat", "schedule_id", schedule.ScheduleID, "occurrence_id", o.OccurrenceID, "work_origin_id", o.WakeOriginID, "receipt_id", result.ReceiptID, "resolution", resolution, "cause", cmd.HoldReason)
	return true
}

func heartbeatResolution(outcome seam.Outcome) (seam.HeartbeatResolution, bool) {
	switch outcome {
	case seam.OutcomeCompleted:
		return seam.HeartbeatResolutionCompleted, true
	case seam.OutcomeFailed:
		return seam.HeartbeatResolutionFailed, true
	case seam.OutcomeCancelled:
		return seam.HeartbeatResolutionCancelled, true
	case seam.OutcomeHeld:
		return seam.HeartbeatResolutionHeld, true
	case seam.OutcomeUncertain:
		return seam.HeartbeatResolutionUncertain, true
	default:
		return "", false
	}
}

func resolutionCommandID(o seam.HeartbeatOccurrence, receipt seam.OpaqueID) seam.OpaqueID {
	sum := sha256.Sum256([]byte(fmt.Sprintf("heartbeat.resolve\x00%s\x00%s\x00%d", o.OccurrenceID, receipt, o.ResolutionRevision)))
	return seam.OpaqueID(hex.EncodeToString(sum[:16]))
}
