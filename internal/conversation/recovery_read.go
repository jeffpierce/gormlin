package conversation

import (
	"context"
	"database/sql"
	"fmt"
	"sort"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// LoadRecoveryAttempts lists this process's provider attempts for a conversation:
// the pending ones, or exactly the named one.
func (s *Store) LoadRecoveryAttempts(_ context.Context, conversationID, attemptID seam.OpaqueID) ([]seam.SavedProviderAttempt, error) {
	f := s.flight()
	f.mu.Lock()
	var attempts []seam.SavedProviderAttempt
	for id, a := range f.attempts {
		if a.ConversationID != conversationID || !((attemptID == "" && a.State == "pending") || id == attemptID) {
			continue
		}
		copied := *a
		if copied.LocalOutcome == "" {
			copied.LocalOutcome = "unrecorded"
		}
		attempts = append(attempts, copied)
	}
	f.mu.Unlock()
	sort.Slice(attempts, func(i, j int) bool { return attempts[i].OperationID < attempts[j].OperationID })
	return attempts, nil
}

func (s *Store) LoadRecoveryAction(ctx context.Context, request seam.RecoveryContinueRequest) (*seam.RecoveryContinueReply, error) {
	return readRecoveryActionTx(ctx, nil, request)
}

// readRecoveryGrant returns the pending native-recovery grant of a conversation.
// The tx parameter is unused (wave C removes it).
func readRecoveryGrant(_ context.Context, _ *ledger.ReadTx, conversationID string) (*seam.RecoveryGrant, error) {
	f := processFlight
	f.mu.Lock()
	defer f.mu.Unlock()
	g := f.grants[seam.OpaqueID(conversationID)]
	if g == nil || g.state != "pending" {
		return nil, nil
	}
	event := f.eventByID(g.EventID)
	if event == nil || event.Kind != "continue_saved" || string(event.Head) != string(g.HeadID) {
		return nil, fmt.Errorf("recovery grant observation unavailable: %w", sql.ErrNoRows)
	}
	observation, _, err := decodeRecoveryRetirementObservation(event.Observation)
	if err != nil {
		return nil, err
	}
	if observation.CredentialSource != g.CredentialSource {
		return nil, fmt.Errorf("recovery grant source changed")
	}
	out := g.RecoveryGrant
	out.NativeHome = observation.NativeHome
	if !out.NativeHome.IsZero() && out.NativeHome.Validate() != nil {
		return nil, fmt.Errorf("recovery grant home is invalid")
	}
	return &out, nil
}
