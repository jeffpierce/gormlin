package conversation

import (
	"context"
	"encoding/json"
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
func (s *Store) settleWakeStop(ctx context.Context, f *flightMemory, w *wakeRecord, row *inboxRecord, item seam.InboxItem, flush func()) (seam.WakeStopReply, error) {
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
			announceQuietChange()
		}()
		flush()
		return s.persistWakeStop(ctx, f, row, item)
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

// Withdrawal is already visible. Only recording waits for a writer that
// began on the same row, and the placement lease protects its transcript.
func (s *Store) persistWakeStop(ctx context.Context, f *flightMemory, row *inboxRecord, item seam.InboxItem) error {
	for {
		changed := quietChanged()
		f.mu.Lock()
		mutating := row.mutating
		f.mu.Unlock()
		if !mutating {
			break
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	ctx, flush := stateNotificationScope(ctx)
	defer flush()
	lease, err := s.homes.ConversationLifecycle().Acquire(ctx, string(item.ConversationID))
	if err != nil {
		return err
	}
	defer lease.Release()
	if _, err := readCoordinate(ctx, item.ConversationID); err != nil {
		return err
	}
	if row.replay != nil && !row.replay.SourceOwned {
		q, err := s.inboxQueue()
		if err == nil {
			_, err = q.settled(item.ItemID, "stopped")
		}
		return err
	}
	name, phase := goalWakeFactName, "superseded"
	if item.Origin == "job" {
		name, phase = jobResultWakeFact, "withdrawn"
	}
	facts, err := s.strictInboxClaimHistory(ctx, item.ConversationID, name)
	if err != nil {
		return err
	}
	// A concurrent edit or settlement may already have withdrawn this wake
	// from durable recovery. Reuse that fact for the in-memory stop receipt.
	for _, raw := range facts {
		var fact struct {
			Phase  string        `json:"phase"`
			ItemID seam.OpaqueID `json:"item_id"`
		}
		if err := json.Unmarshal(raw, &fact); err != nil {
			return err
		}
		if fact.ItemID == item.ItemID && fact.Phase == phase {
			return nil
		}
	}
	if item.Origin == "goal" {
		return s.supersedeGoalWake(ctx, item)
	}
	return s.supersedeJobWake(ctx, item)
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
