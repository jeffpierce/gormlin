package heartbeatruntime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// reconcile settles an enrolled occurrence from the real inbox result. It
// reports true when the occurrence is already settled from that result.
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
	cmd := seam.HeartbeatOccurrenceResolution{CommandID: resolutionCommandID(o, result.ReceiptID), OccurrenceID: o.OccurrenceID, ExpectedResolutionRevision: o.ResolutionRevision, Resolution: resolution, ReferenceID: result.ReceiptID, HoldReason: terminalCause(result)}
	if _, _, err = s.Store.ResolveOccurrenceTx(ctx, nil, o.PrincipalID, cmd); err != nil {
		s.Logger.Warn("heartbeat.resolve_failed", "module", "heartbeat", "occurrence_id", o.OccurrenceID, "cause", err.Error())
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
