package conversation

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A retained wake is withdrawn before its recovery fact is written. Keep the
// original receipt identity until the exact withdrawal is confirmed.
type wakeStopWrite struct {
	receipt seam.WakeStopReceipt
	busy    bool
	unknown bool
}

// settleWakeStop enters and leaves with f.mu held. Only the exact wake owns
// the write, so a slow transcript cannot block unrelated inbox controls.
func (s *Store) settleWakeStop(ctx context.Context, f *flightMemory, w *wakeRecord, item seam.InboxItem, flush func()) (seam.WakeStopReply, error) {
	a := w.stopping
	if a.busy {
		return seam.WakeStopReply{}, journalError(seam.CodeConversationBusy, "wake_stop_recording",
			"The wake was withdrawn and its recovery record is still being saved.")
	}
	if a.unknown {
		return seam.WakeStopReply{}, wakeStopWriteError(true)
	}
	err := func() error {
		a.busy = true
		a.unknown = true // If the writer panics, preserve the attempt for review.
		f.mu.Unlock()
		defer func() {
			f.mu.Lock()
			a.busy = false
		}()
		flush()
		var err error
		if item.Origin == "goal" {
			err = s.supersedeGoalWake(ctx, item)
		} else {
			err = s.supersedeJobWake(ctx, item)
		}
		return err
	}()
	var attempted *TranscriptAppendError
	a.unknown = errors.As(err, &attempted) && attempted.MayHaveWritten
	if err != nil {
		s.log.Warn("conversation.wake.stop_write_failed", "module", "conversation", "work_origin_id", item.ItemID,
			"conversation_id", item.ConversationID, "stop_id", a.receipt.StopID, "cause", err.Error(), "outcome_unknown", a.unknown)
		return seam.WakeStopReply{}, errors.Join(wakeStopWriteError(a.unknown), err)
	}
	w.stop, w.stopping = &a.receipt, nil
	saved := a.receipt
	s.log.Info("conversation.wake.stopped", "module", "conversation", "work_origin_id", item.ItemID, "stop_id", saved.StopID)
	return seam.WakeStopReply{Disposition: "stopped", Stop: &saved}, nil
}

func wakeStopWriteError(unknown bool) error {
	err := seam.TypedError{
		Code: seam.CodeDispatchJournalFailed, Phase: seam.PhaseCommit,
		Retryability: seam.RetrySafeAfterBackoff, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionNone, Presentation: seam.PresentationOperatorAttention,
		Message:         "The wake was withdrawn, but its recovery record could not be saved. Retry this stop.",
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/conversation", Type: "wake_stop_write_failed"},
	}
	if unknown {
		err.Retryability = seam.RetryNever
		err.Message = "The wake was withdrawn, but the recovery record outcome is unknown."
		err.UnderlyingCause.Type = "wake_stop_write_unknown"
	}
	return err
}
