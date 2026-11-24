package conversation

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// discordSettle runs one background writer for the transcript lines of Discord
// outcomes (and reroutes) that could not be saved when they happened. Nothing
// waits on it. The backoff and wait group are package values so a test can
// shorten the wait and wait for the writer.
var (
	discordSettleBackoff = []time.Duration{500 * time.Millisecond, time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 15 * time.Second, 30 * time.Second}
	discordSettleWG      sync.WaitGroup
)

// startDiscordOutcomeSettle starts the writer unless one is running. The caller
// holds discordRerouteBook.mu and has already put its outcome in
// discordRerouteBook.outcomes; the writer's last check is under the same lock.
func (s *Store) startDiscordOutcomeSettle() {
	if discordRerouteBook.settling {
		return
	}
	discordRerouteBook.settling = true
	discordSettleWG.Add(1)
	go s.settleDiscordOutcomes()
}

func (s *Store) settleDiscordOutcomes() {
	defer discordSettleWG.Done()
	started := time.Now()
	for attempt := 0; ; attempt++ {
		err := s.reconcilePendingDiscordOutcomes(context.Background())
		discordRerouteBook.mu.Lock()
		left := len(discordRerouteBook.outcomes)
		if left == 0 || attempt >= len(discordSettleBackoff) {
			discordRerouteBook.settling = false
			discordRerouteBook.mu.Unlock()
			if left == 0 {
				s.log.Info("conversation.discord.receipts_settled", "module", "conversation", "attempts", attempt+1, "elapsed_ms", time.Since(started).Milliseconds())
			} else {
				s.log.Warn("conversation.discord.receipts_unsettled", "module", "conversation", "attempts", attempt+1, "outcomes_left", left, "cause", fmt.Sprint(err),
					"effect", "the outcomes are recorded in memory and are not sent again; their transcript lines are incomplete")
			}
			return
		}
		discordRerouteBook.mu.Unlock()
		s.log.Warn("conversation.discord.receipt_retry", "module", "conversation", "attempt", attempt+1, "outcomes_left", left,
			"retry_in_ms", discordSettleBackoff[attempt].Milliseconds(), "cause", fmt.Sprint(err))
		time.Sleep(discordSettleBackoff[attempt])
	}
}

// startDiscordRerouteFactSettle saves the transcript line of a reroute that
// was already applied in memory.
func (s *Store) startDiscordRerouteFactSettle(reservation *discordRerouteReservation, first error) {
	discordSettleWG.Add(1)
	go func() {
		defer discordSettleWG.Done()
		for attempt := 0; attempt < len(discordSettleBackoff); attempt++ {
			time.Sleep(discordSettleBackoff[attempt])
			err := reconcileDiscordRerouteFact(context.Background(), reservation)
			if err == nil {
				s.log.Info("conversation.discord.reroute_line_saved", "module", "conversation", "delivery_id", reservation.delivery.DeliveryID,
					"old_delivery_id", reservation.line.OldDeliveryID, "attempts", attempt+1)
				return
			}
			s.log.Warn("conversation.discord.reroute_line_retry", "module", "conversation", "delivery_id", reservation.delivery.DeliveryID,
				"attempt", attempt+1, "cause", err.Error())
		}
		s.log.Warn("conversation.discord.reroute_line_unsaved", "module", "conversation", "delivery_id", reservation.delivery.DeliveryID,
			"old_delivery_id", reservation.line.OldDeliveryID, "cause", first.Error(),
			"effect", "the reroute is applied in memory; its transcript line is incomplete")
	}()
}

// reconcileDiscordOutcome retries only the local transcript fact. It never
// calls the REST sender and keeps the exact fact value that previously lacked
// a durable acknowledgement.
func reconcileDiscordOutcome(ctx context.Context, reservation *discordOutcomeReservation) error {
	if reservation == nil || reservation.err == nil {
		return nil
	}
	var name string
	var value any
	if reservation.deliveredLine != nil {
		name, value = factDiscordDelivered, reservation.deliveredLine
	} else if reservation.attemptLine != nil {
		name, value = factDiscordDeliveryAttempt, reservation.attemptLine
	} else {
		return fmt.Errorf("conversation: the Discord delivery record has no attempt or result to save")
	}
	conversationID := string(reservation.observed.ConversationID)
	if confirmed, err := reconcileTranscriptFact(ctx, conversationID, name, value, reservation.err); err != nil || confirmed {
		if confirmed && err == nil {
			notifyActivityContext(ctx, conversationID)
		}
		return err
	}
	files, err := settledFiles()
	if err != nil {
		return err
	}
	if err := files.AppendFact(ctx, conversationID, name, value); err != nil {
		reservation.err = err
		if confirmed, reconcileErr := reconcileTranscriptFact(ctx, conversationID, name, value, err); confirmed && reconcileErr == nil {
			notifyActivityContext(ctx, conversationID)
			return nil
		} else if reconcileErr != nil {
			return errors.Join(err, reconcileErr)
		}
		return err
	}
	return nil
}

func reconcileDiscordRerouteFact(ctx context.Context, reservation *discordRerouteReservation) error {
	if reservation == nil {
		return fmt.Errorf("conversation: Discord reroute reservation is unavailable")
	}
	conversationID := string(reservation.delivery.ConversationID)
	if reservation.err != nil {
		var attempted *TranscriptAppendError
		if errors.As(reservation.err, &attempted) {
			confirmed, err := reconcileTranscriptFact(ctx, conversationID, factDiscordRerouted, reservation.line, reservation.err)
			if err != nil || confirmed {
				if confirmed && err == nil {
					notifyActivityContext(ctx, conversationID)
				}
				return err
			}
		}
	}
	files, err := settledFiles()
	if err != nil {
		return err
	}
	if err := files.AppendFact(ctx, conversationID, factDiscordRerouted, reservation.line); err != nil {
		reservation.err = err
		if confirmed, reconcileErr := reconcileTranscriptFact(ctx, conversationID, factDiscordRerouted, reservation.line, err); confirmed && reconcileErr == nil {
			notifyActivityContext(ctx, conversationID)
			return nil
		} else if reconcileErr != nil {
			return errors.Join(err, reconcileErr)
		}
		return err
	}
	reservation.err = nil
	return nil
}

// reconcilePendingDiscordOutcomes saves every outcome line that is still owed.
// It works on copies so the shared reservation is only touched under the lock.
func (s *Store) reconcilePendingDiscordOutcomes(ctx context.Context) error {
	discordRerouteBook.mu.Lock()
	pending := make(map[seam.OpaqueID]*discordOutcomeReservation, len(discordRerouteBook.outcomes))
	copies := make(map[seam.OpaqueID]discordOutcomeReservation, len(discordRerouteBook.outcomes))
	for id, outcome := range discordRerouteBook.outcomes {
		pending[id], copies[id] = outcome, *outcome
	}
	discordRerouteBook.mu.Unlock()
	var failed error
	for id, outcome := range pending {
		work := copies[id]
		if err := reconcileDiscordOutcome(ctx, &work); err != nil {
			failed = errors.Join(failed, fmt.Errorf("conversation: save Discord outcome line %s: %w", id, err))
			discordRerouteBook.mu.Lock()
			if discordRerouteBook.outcomes[id] == outcome {
				outcome.err = work.err
			}
			discordRerouteBook.mu.Unlock()
			continue
		}
		discordRerouteBook.mu.Lock()
		if discordRerouteBook.outcomes[id] != outcome {
			discordRerouteBook.mu.Unlock()
			continue
		}
		st := discordState
		st.mu.Lock()
		if rec := st.deliveries[id]; rec != nil && sameDiscordDeliveryIdentity(rec.delivery, outcome.observed) {
			applyDiscordObservedOutcome(st, discordRerouteBook.to, discordRerouteBook.byOld, discordRerouteBook.starts,
				rec, seam.SurfaceEndpoint{}, outcome.observed, outcome.observed.Cause, time.Now().UTC())
			delete(discordRerouteBook.outcomes, id)
		}
		st.mu.Unlock()
		discordRerouteBook.mu.Unlock()
	}
	return failed
}

func sameDiscordObservation(a, b seam.DiscordDelivery) bool {
	return sameDiscordDeliveryIdentity(a, b) && a.Status == b.Status && a.AttemptID == b.AttemptID &&
		a.ObservedConfigRevision == b.ObservedConfigRevision && a.CredentialGeneration == b.CredentialGeneration &&
		a.Cause == b.Cause && a.NextAttemptAt.Equal(b.NextAttemptAt) && a.AttemptedAt.Equal(b.AttemptedAt) &&
		discordRemoteIDsExtend(a.RemoteMessageIDs, b.RemoteMessageIDs) && discordRemoteIDsExtend(b.RemoteMessageIDs, a.RemoteMessageIDs)
}
