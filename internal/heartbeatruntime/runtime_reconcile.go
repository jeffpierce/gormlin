package heartbeatruntime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/heartbeat"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// reconcile ends a queued run from what became of its inbox item. A run that
// already ended keeps its end. One queued before a restart is read from the
// saved inbox: while its item is still queued there it is this process's run
// like any other, and once the item is gone the run was cut off.
func (s *Service) reconcile(o seam.HeartbeatOccurrence) {
	if heartbeat.RunEnded(o) || o.WakeOriginID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(s.Lifetime, 3*time.Second)
	defer cancel()
	producer, err := s.occurrenceProducer(s.Lifetime, o)
	if err != nil {
		s.resultUnread(o, err)
		return
	}
	read, restored := s.Conversations.ReadInboxWake, s.Store.RestoredOccurrence(o.PrincipalID, o.OccurrenceID)
	if restored {
		read = s.Conversations.ReadRestoredInboxWake
	}
	view, err := read(ctx, producer, o.WakeOriginID)
	end, ended := wakeEnd(view, err)
	if !ended {
		if err != nil {
			s.resultUnread(o, err)
			return
		}
		if restored {
			s.Store.AdoptOccurrence(o.OccurrenceID)
			s.Logger.Info("heartbeat.run_kept_after_restart", "module", "heartbeat", "schedule_id", o.ScheduleID, "occurrence_id", o.OccurrenceID, "work_origin_id", o.WakeOriginID,
				"cause", "inbox_item_"+string(view.Item.State), "effect", "the run queued before the restart can still run; it blocks the next due run and ends with its own result")
		}
		s.notes.Recover(s.Logger, "result:"+string(o.OccurrenceID), "heartbeat.result_read_recovered", "module", "heartbeat", "occurrence_id", o.OccurrenceID)
		return
	}
	s.resolveRun(ctx, o, end)
}

func (s *Service) resolveRun(ctx context.Context, o seam.HeartbeatOccurrence, end seam.HeartbeatOccurrenceResolution) {
	if end.ReferenceID == "" {
		end.ReferenceID = o.WakeOriginID
	}
	end.CommandID, end.OccurrenceID = resolutionCommandID(o, end.ReferenceID), o.OccurrenceID
	if _, err := s.Store.ResolveOccurrence(ctx, o.PrincipalID, end); err != nil {
		s.retryLater()
		s.notes.Fail(s.Logger, slog.LevelWarn, "resolve:"+string(o.OccurrenceID), err.Error(), "heartbeat.resolve_failed", "module", "heartbeat", "occurrence_id", o.OccurrenceID, "effect", "occurrence stays unresolved; retried on a backoff", "cause", err.Error())
		return
	}
	s.notes.Clear("result:" + string(o.OccurrenceID))
	s.notes.Recover(s.Logger, "resolve:"+string(o.OccurrenceID), "heartbeat.resolve_recovered", "module", "heartbeat", "occurrence_id", o.OccurrenceID)
}

func (s *Service) resultUnread(o seam.HeartbeatOccurrence, err error) {
	s.retryLater()
	s.notes.Fail(s.Logger, slog.LevelInfo, "result:"+string(o.OccurrenceID), err.Error(), "heartbeat.result_read_failed", "module", "heartbeat", "schedule_id", o.ScheduleID, "occurrence_id", o.OccurrenceID,
		"cause", err.Error(), "will_retry", true, "effect", "whether the run ended is unknown, so it still blocks the next due run; read again on a backoff")
}

// wakeEnd says how a queued run ended, if it did. An accepted run with no
// result is still running: that is also how one looks that waits on a
// permission question or is parked at a ceiling, and it can still go on. A run
// that never reached the model ended when its inbox item was removed (the
// operator took it back) or failed, or went with its deleted conversation. A
// run of an earlier process whose item is no longer queued was accepted there:
// nothing of it runs in this process, so it was cut off.
func wakeEnd(view seam.InboxDelivery, readErr error) (seam.HeartbeatOccurrenceResolution, bool) {
	var end seam.HeartbeatOccurrenceResolution
	if readErr != nil {
		typed, ok := asTyped(readErr)
		if !ok || typed.Code != seam.CodeConversationMissing {
			return end, false
		}
		switch typed.UnderlyingCause.Type {
		case "inbox_item_missing":
			end.HoldReason = "conversation_deleted"
		case conversation.WakeGoneAtRestart:
			end.HoldReason = heartbeat.RestartHoldReason
		default:
			return end, false
		}
		end.Resolution = seam.HeartbeatResolutionInterrupted
		return end, true
	}
	if view.Accepted != nil && view.Accepted.State == seam.AcceptanceAccepted {
		if view.Result == nil || view.Result.ReceiptID == "" {
			return end, false
		}
		resolution, ok := heartbeatResolution(view.Result.Outcome)
		end.Resolution, end.ReferenceID, end.HoldReason = resolution, view.Result.ReceiptID, terminalCause(view.Result)
		return end, ok
	}
	switch view.Item.State {
	case seam.InboxStateRemoved, seam.InboxStateCancelled:
		end.Resolution, end.HoldReason = seam.HeartbeatResolutionCancelled, "inbox_removed"
	case seam.InboxStateFailed:
		end.Resolution, end.HoldReason = seam.HeartbeatResolutionFailed, "inbox_delivery_failed"
		if view.Item.Cause != "" {
			end.HoldReason = boundCause("inbox_delivery_failed: " + view.Item.Cause)
		}
	default:
		return end, false
	}
	return end, true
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
