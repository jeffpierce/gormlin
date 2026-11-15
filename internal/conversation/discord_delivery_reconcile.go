package conversation

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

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
		return fmt.Errorf("conversation: Discord outcome reconciliation has no fact payload")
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

func (s *Store) reconcilePendingDiscordOutcomes(ctx context.Context) error {
	discordRerouteBook.mu.Lock()
	pending := make(map[seam.OpaqueID]*discordOutcomeReservation, len(discordRerouteBook.outcomes))
	for id, outcome := range discordRerouteBook.outcomes {
		pending[id] = outcome
	}
	discordRerouteBook.mu.Unlock()
	for id, outcome := range pending {
		if err := reconcileDiscordOutcome(ctx, outcome); err != nil {
			return fmt.Errorf("conversation: reconcile Discord outcome %s: %w", id, err)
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
	return nil
}

func sameDiscordObservation(a, b seam.DiscordDelivery) bool {
	return sameDiscordDeliveryIdentity(a, b) && a.Status == b.Status && a.AttemptID == b.AttemptID &&
		a.ObservedConfigRevision == b.ObservedConfigRevision && a.CredentialGeneration == b.CredentialGeneration &&
		a.Cause == b.Cause && a.NextAttemptAt.Equal(b.NextAttemptAt) && a.AttemptedAt.Equal(b.AttemptedAt) &&
		discordRemoteIDsExtend(a.RemoteMessageIDs, b.RemoteMessageIDs) && discordRemoteIDsExtend(b.RemoteMessageIDs, a.RemoteMessageIDs)
}
