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
	r := intent.Request
	if err := validateStopTarget(ctx, s, intent); err != nil {
		return intent, err
	}
	f := s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, used := f.stops[r.CommandID]; used {
		return intent, errors.New("stop requires a new recovery command identity")
	}
	event := f.eventByID(r.ObservationID)
	if event == nil || event.Kind != "inspection" || event.Operation != r.AttemptOperationID || event.Conversation != r.ConversationID ||
		event.Head != r.ExpectedHeadID || event.Generation != r.ExpectedGeneration {
		return intent, errors.New("stop observation does not belong to the accepted attempt and head")
	}
	raw, err := json.Marshal(intent)
	if err != nil {
		return intent, err
	}
	saved := intent
	saved.Reply = nil
	f.stops[r.CommandID] = &saved
	f.events = append(f.events, &recoveryEvent{ID: seam.NewOpaqueID(), Operation: r.AttemptOperationID, Conversation: r.ConversationID, Head: r.ExpectedHeadID,
		Generation: r.ExpectedGeneration, Kind: "stop_intent", Observation: string(raw), CreatedAt: intent.CreatedAt, ActionCommand: r.CommandID, Result: "{}"})
	intent.InterruptReserved = f.stopInterruptReserved(r.AttemptOperationID)
	s.log.Info("conversation.recovery.stop_begun", "module", "conversation", "command_id", r.CommandID, "operation_id", r.AttemptOperationID, "interrupt_reserved", intent.InterruptReserved)
	return intent, nil
}

// Recheck coordinates immediately before reserving the sole possible
// interrupt. A failure after this point must reconcile, never repeat the effect.
func (s *Store) ReserveRecoveryInterrupt(ctx context.Context, commandID seam.OpaqueID) error {
	f := s.flight()
	f.mu.Lock()
	stop := f.stops[commandID]
	var intent seam.RecoveryStopIntent
	if stop != nil {
		intent = *stop
	}
	f.mu.Unlock()
	if stop == nil {
		return conversationMissing("recovery_stop_missing")
	}
	if err := validateStopTarget(ctx, s, intent); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if stop.InterruptReserved || f.stopInterruptReserved(intent.Request.AttemptOperationID) {
		return errors.New("an interrupt is already reserved; reconcile without another interrupt")
	}
	stop.InterruptReserved = true
	raw, _ := json.Marshal(intent)
	s.appendStopEventLocked(f, intent, seam.NewOpaqueID(), "stop_interrupt_reserved", string(raw), nil)
	s.log.Info("conversation.recovery.interrupt_reserved", "module", "conversation", "command_id", commandID, "operation_id", intent.Request.AttemptOperationID)
	return nil
}

func validateStopTarget(ctx context.Context, s *Store, intent seam.RecoveryStopIntent) error {
	r := intent.Request
	head, err := readHead(ctx, nil, string(r.ConversationID))
	if err != nil {
		return err
	}
	if head.HeadID != string(r.ExpectedHeadID) || head.Generation != int64(r.ExpectedGeneration) {
		return errors.New("stop conversation head changed")
	}
	f := s.flight()
	f.mu.Lock()
	attempt := f.attempts[r.AttemptOperationID]
	var session seam.ProviderSession
	var decision seam.ContinuationDecision
	ok := attempt != nil && attempt.State == "pending" && attempt.ConversationID == r.ConversationID && attempt.AcceptedHead == seam.OpaqueID(head.HeadID)
	if ok {
		session, decision = attempt.Session, attempt.Decision
	}
	f.mu.Unlock()
	if !ok {
		return conversationMissing("recovery_stop_attempt")
	}
	if session.ProviderSessionID != intent.Session.ProviderSessionID || session.ProviderTurnID != intent.Session.ProviderTurnID || decision.CredentialSource != intent.CredentialSource || intent.CredentialSource == "" {
		return errors.New("stop provider coordinates or profile affinity changed")
	}
	return nil
}

// appendStopEventLocked records a stop event; f.mu is held.
func (s *Store) appendStopEventLocked(f *flightMemory, intent seam.RecoveryStopIntent, eventID seam.OpaqueID, kind, evidence string, reply []byte) {
	r := intent.Request
	f.events = append(f.events, &recoveryEvent{ID: eventID, Operation: r.AttemptOperationID, Conversation: r.ConversationID, Head: r.ExpectedHeadID,
		Generation: r.ExpectedGeneration, Kind: kind, Observation: evidence, CreatedAt: time.Now().UTC(), Result: string(reply)})
}
