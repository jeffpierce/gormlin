package heartbeatruntime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// reconcile settles an enrolled occurrence from the real inbox result. It
// reports true when the occurrence is already settled from that result.
func (s *Service) reconcile(schedule seam.HeartbeatSchedule) bool {
	// Historical transcript recovery may walk older bounded chunks. Real
	// 195 MB transcripts needed 1.124 s for the oldest wake in the copy
	// witness, while recent wakes stopped after 1–2 chunks; allow cold-I/O headroom.
	ctx, cancel := context.WithTimeout(s.Lifetime, 3*time.Second)
	defer cancel()
	o, err := s.Store.ReadOccurrence(ctx, schedule.PrincipalID, schedule.LastOccurrenceID)
	if err == nil && o.Resolution != seam.HeartbeatResolutionCompleted && o.Resolution != seam.HeartbeatResolutionOperatorReleased {
		if restarted, exact := s.Store.RestartProvenance(o.PrincipalID, o.OccurrenceID); restarted {
			if !exact {
				return false
			}
			return s.reconcileFromTranscript(ctx, schedule, o)
		}
	}
	if err != nil || o.WakeOriginID == "" || o.Resolution == seam.HeartbeatResolutionCompleted || o.Resolution == seam.HeartbeatResolutionOperatorReleased {
		return false
	}
	producer, _, err := s.OpenProducer(ctx, s.Lifetime, o.OccurrenceID)
	if err != nil {
		return false
	}
	observation, err := s.Conversations.ReadInboxWake(ctx, producer, o.WakeOriginID)
	if err != nil || observation.Accepted == nil || observation.Accepted.State != seam.AcceptanceAccepted || observation.Result == nil {
		return false
	}
	result := observation.Result
	resolution, ok := heartbeatResolution(result.Outcome)
	if !ok || result.ReceiptID == "" {
		return false
	}
	if o.Resolution != "" && o.ResolutionReferenceID == result.ReceiptID {
		return true
	}
	cmd := seam.HeartbeatOccurrenceResolution{CommandID: resolutionCommandID(o, result.ReceiptID), OccurrenceID: o.OccurrenceID, Resolution: resolution, ReferenceID: result.ReceiptID, HoldReason: terminalCause(result)}
	if _, err = s.Store.ResolveOccurrence(ctx, o.PrincipalID, cmd); err != nil {
		s.retryLater()
		s.notes.Fail(s.Logger, slog.LevelWarn, "resolve:"+string(o.OccurrenceID), err.Error(), "heartbeat.resolve_failed", "module", "heartbeat", "occurrence_id", o.OccurrenceID, "effect", "occurrence stays unresolved; retried on a backoff", "cause", err.Error())
		return false
	}
	s.notes.Recover(s.Logger, "resolve:"+string(o.OccurrenceID), "heartbeat.resolve_recovered", "module", "heartbeat", "occurrence_id", o.OccurrenceID)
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
	case seam.OutcomeInterrupted:
		return seam.HeartbeatResolutionInterrupted, true
	default:
		return "", false
	}
}

func resolutionCommandID(o seam.HeartbeatOccurrence, receipt seam.OpaqueID) seam.OpaqueID {
	sum := sha256.Sum256([]byte(fmt.Sprintf("heartbeat.resolve\x00%s\x00%s\x00%d", o.OccurrenceID, receipt, o.ResolutionRevision)))
	return seam.OpaqueID(hex.EncodeToString(sum[:16]))
}

// reconcileFromTranscript settles an occurrence that an earlier process left
// unresolved. Its wake was queued in that process's inbox, so the destination
// conversation's transcript is the record: if its turn committed a result, the
// occurrence takes that outcome; otherwise it stays held as interrupted until
// the operator releases it. Nothing is re-run.
func (s *Service) reconcileFromTranscript(ctx context.Context, schedule seam.HeartbeatSchedule, o seam.HeartbeatOccurrence) bool {
	wake, err := s.Conversations.ReadHistoricalTranscriptWakeSince(ctx, o.Destination, heartbeatInboxSourceRef(o), o.CreatedAt.Add(-5*time.Minute))
	if err != nil {
		s.retryLater()
		s.notes.Fail(s.Logger, slog.LevelWarn, "transcript:"+string(o.OccurrenceID), err.Error(), "heartbeat.transcript_read_failed", "module", "heartbeat", "occurrence_id", o.OccurrenceID, "effect", "occurrence stays unresolved; retried on a backoff", "cause", err.Error())
		return false
	}
	s.notes.Recover(s.Logger, "transcript:"+string(o.OccurrenceID), "heartbeat.transcript_read_recovered", "module", "heartbeat", "occurrence_id", o.OccurrenceID)
	if wake == nil || wake.Result == nil || wake.Result.ReceiptID == "" {
		return false
	}
	resolution, ok := heartbeatResolution(wake.Result.Outcome)
	if !ok || resolution == seam.HeartbeatResolutionInterrupted {
		return false
	}
	if o.ResolutionReferenceID == wake.Result.ReceiptID {
		return true
	}
	if err := s.Store.RememberRestartedWake(o.PrincipalID, o.OccurrenceID, wake.WorkOriginID); err != nil {
		s.retryLater()
		s.notes.Fail(s.Logger, slog.LevelWarn, "transcript_identity:"+string(o.OccurrenceID), err.Error(), "heartbeat.transcript_identity_failed", "cause", err.Error())
		return false
	}
	cmd := seam.HeartbeatOccurrenceResolution{CommandID: resolutionCommandID(o, wake.Result.ReceiptID), OccurrenceID: o.OccurrenceID, Resolution: resolution, ReferenceID: wake.Result.ReceiptID, HoldReason: terminalCause(wake.Result)}
	if _, err = s.Store.ResolveOccurrence(ctx, o.PrincipalID, cmd); err != nil {
		s.retryLater()
		s.notes.Fail(s.Logger, slog.LevelWarn, "resolve:"+string(o.OccurrenceID), err.Error(), "heartbeat.resolve_failed", "module", "heartbeat", "occurrence_id", o.OccurrenceID, "effect", "occurrence stays unresolved; retried on a backoff", "cause", err.Error())
		return false
	}
	s.notes.Recover(s.Logger, "resolve:"+string(o.OccurrenceID), "heartbeat.resolve_recovered", "module", "heartbeat", "occurrence_id", o.OccurrenceID)
	s.Logger.Info("heartbeat.occurrence_resolved_from_transcript", "module", "heartbeat", "schedule_id", schedule.ScheduleID, "occurrence_id", o.OccurrenceID, "operation_id", wake.OperationID, "receipt_id", wake.Result.ReceiptID, "resolution", resolution)
	return true
}
