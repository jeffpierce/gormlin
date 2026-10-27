package conversation

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Recovery is about operations of this process whose provider attempt was
// interrupted. Attempts, inspections and grants live only as long as the
// process; nothing here is a durable table.

type recoveryEvent struct {
	ID, Operation, Conversation, Head seam.OpaqueID
	Generation                        int
	Kind                              string
	Observation                       string // raw JSON, see decodeRecoveryRetirementObservation
	CreatedAt                         time.Time
	ActionCommand                     seam.OpaqueID
	Result                            string
}

type recoveryGrant struct {
	seam.RecoveryGrant
	conversation seam.OpaqueID
	state        string
	consumedBy   string
}

// RecordProviderAttempt is called by the dispatch owner when a provider
// attempt begins, so an interruption can be inspected and recovered.
func (s *Store) RecordProviderAttempt(attempt seam.SavedProviderAttempt) {
	f := s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	copied := attempt
	f.attempts[attempt.OperationID] = &copied
	s.log.Info("conversation.recovery.attempt_recorded", "module", "conversation", "operation_id", attempt.OperationID,
		"conversation_id", attempt.ConversationID, "state", attempt.State)
}

// SetProviderAttemptState moves a recorded attempt to a terminal local state.
func (s *Store) SetProviderAttemptState(operation seam.OpaqueID, state string) error {
	f := s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	a := f.attempts[operation]
	if a == nil {
		return conversationMissing("recovery_attempt_missing")
	}
	s.log.Info("conversation.recovery.attempt_state", "module", "conversation", "operation_id", operation, "from_state", a.State, "to_state", state)
	a.State = state
	return nil
}

// eventByID and eventByCommand are called with f.mu held.
func (f *flightMemory) eventByID(id seam.OpaqueID) *recoveryEvent {
	for _, e := range f.events {
		if e.ID == id {
			return e
		}
	}
	return nil
}

func (f *flightMemory) eventByCommand(id seam.OpaqueID) *recoveryEvent {
	for _, e := range f.events {
		if e.ActionCommand == id && id != "" {
			return e
		}
	}
	return nil
}
