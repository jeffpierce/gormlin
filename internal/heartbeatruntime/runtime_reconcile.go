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
	ctx, cancel := context.WithTimeout(s.Lifetime, 3*time.Second)
	defer cancel()
	o, err := s.Store.ReadOccurrence(ctx, schedule.PrincipalID, schedule.LastOccurrenceID)
	if err != nil || o.Resolution == seam.HeartbeatResolutionCompleted || o.Resolution == seam.HeartbeatResolutionOperatorReleased {
		return false
	}
	if s.Store.RestoredOccurrence(o.PrincipalID, o.OccurrenceID) {
		// Reconstructed from the schedule's saved record at load: its wake
		// handle belonged to the previous process. Its saved resolution is the
		// record; there is no live inbox item to read.
		return false
	}
	if o.WakeOriginID == "" {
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
