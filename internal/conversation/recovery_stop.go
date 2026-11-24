package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// stopInterruptReserved reports whether any stop of this attempt holds the
// single possible interrupt. f.mu is held.
func (f *flightMemory) stopInterruptReserved(attempt seam.OpaqueID) bool {
	for _, stop := range f.stops {
		if stop.Request.AttemptOperationID == attempt && stop.InterruptReserved {
			return true
		}
	}
	return false
}

func (s *Store) LoadRecoveryStop(_ context.Context, commandID seam.OpaqueID) (*seam.RecoveryStopIntent, error) {
	f := s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	stop := f.stops[commandID]
	if stop == nil {
		return nil, nil
	}
	out := *stop
	out.InterruptReserved = f.stopInterruptReserved(stop.Request.AttemptOperationID)
	return &out, nil
}

func (s *Store) BeginRecoveryStop(ctx context.Context, intent seam.RecoveryStopIntent) (seam.RecoveryStopIntent, error) {
	if err := ctx.Err(); err != nil {
		return intent, err
	}
	r := intent.Request
	f := s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.validateStopTarget(intent); err != nil {
		return intent, err
	}
	if _, used := f.stops[r.CommandID]; used {
		return intent, errors.New("stop requires a new recovery command identity")
	}

	raw, err := json.Marshal(intent)
	if err != nil {
		return intent, err
	}
	saved := intent
	saved.Reply = nil
	f.stops[r.CommandID] = &saved
	f.events = append(f.events, &recoveryEvent{ID: seam.NewOpaqueID(), Operation: r.AttemptOperationID, Conversation: r.ConversationID, Head: r.HeadID,
		Generation: r.Generation, Kind: "stop_intent", Observation: string(raw), CreatedAt: intent.CreatedAt, ActionCommand: r.CommandID, Result: "{}"})
	intent.InterruptReserved = f.stopInterruptReserved(r.AttemptOperationID)
	s.log.Info("conversation.recovery.stop_begun", "module", "conversation", "command_id", r.CommandID, "operation_id", r.AttemptOperationID, "interrupt_reserved", intent.InterruptReserved)
	return intent, nil
}

// Recheck the exact provider attempt immediately before the interrupt. A repeat stop of the
// same attempt is a success: the first interrupt may not have been confirmed, and
// stopping an already stopping turn is harmless, so the interrupt is sent again.
func (s *Store) ReserveRecoveryInterrupt(ctx context.Context, commandID seam.OpaqueID) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f := s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	stop := f.stops[commandID]
	if stop == nil {
		return conversationMissing("recovery_stop_missing")
	}
	intent := *stop
	if err := f.validateStopTarget(intent); err != nil {
		return err
	}
	repeat := stop.InterruptReserved || f.stopInterruptReserved(intent.Request.AttemptOperationID)
	stop.InterruptReserved = true
	if repeat {
		s.log.Info("conversation.recovery.interrupt_resent", "module", "conversation", "command_id", commandID, "operation_id", intent.Request.AttemptOperationID,
			"decision_point", "recovery_stop", "effect", "an earlier stop of this attempt already reserved an interrupt; it is sent again and this stop succeeds")
		return nil
	}
	raw, _ := json.Marshal(intent)
	s.appendStopEventLocked(f, intent, seam.NewOpaqueID(), "stop_interrupt_reserved", string(raw), nil)
	s.log.Info("conversation.recovery.interrupt_reserved", "module", "conversation", "command_id", commandID, "operation_id", intent.Request.AttemptOperationID)
	return nil
}

// validateStopTarget runs with f.mu held. Stop never writes a transcript.
func (f *flightMemory) validateStopTarget(intent seam.RecoveryStopIntent) error {
	r := intent.Request
	attempt := f.attempts[r.AttemptOperationID]
	if attempt == nil || attempt.State != "pending" || attempt.ConversationID != r.ConversationID {
		return conversationMissing("recovery_stop_attempt")
	}
	if attempt.Session.ProviderSessionID != intent.Session.ProviderSessionID || attempt.Session.ProviderTurnID != intent.Session.ProviderTurnID || attempt.Decision.CredentialSource != intent.CredentialSource || intent.CredentialSource == "" {
		return errors.New("stop provider coordinates or profile affinity changed")
	}
	return nil
}

// appendStopEventLocked records a stop event; f.mu is held.
func (s *Store) appendStopEventLocked(f *flightMemory, intent seam.RecoveryStopIntent, eventID seam.OpaqueID, kind, evidence string, reply []byte) {
	r := intent.Request
	f.events = append(f.events, &recoveryEvent{ID: eventID, Operation: r.AttemptOperationID, Conversation: r.ConversationID, Head: r.HeadID,
		Generation: r.Generation, Kind: kind, Observation: evidence, CreatedAt: time.Now().UTC(), Result: string(reply)})
}
