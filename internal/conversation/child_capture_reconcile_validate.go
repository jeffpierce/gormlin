package conversation

import (
	"fmt"
	"reflect"
)

// qualifyPendingCaptureAttempt checks the frozen in-memory attempt before the
// storage Sync/revision join. It does not treat the preimage as no-effect proof.
func qualifyPendingCaptureAttempt(snapshot pendingCaptureSnapshot) error {
	obs := snapshot.Observation
	if snapshot.Command.ChildWorkOriginID != obs.ChildWorkOriginID || snapshot.Command.Source != obs.Source || snapshot.Producer != obs.Producer ||
		snapshot.Expected.ID != string(obs.ChildWorkOriginID) || snapshot.Attempted.ID != snapshot.Expected.ID ||
		snapshot.Expected.Kind != childJobKind || snapshot.Attempted.Kind != childJobKind ||
		snapshot.Expected.Owner != snapshot.Attempted.Owner || !snapshot.Expected.CreatedAt.Equal(snapshot.Attempted.CreatedAt) || snapshot.Attempted.UpdatedAt.IsZero() {
		return fmt.Errorf("pending child result attempt identity is inconsistent")
	}
	_, _, found, err := captureSettlementEvidence(snapshot.Attempted, obs)
	if err != nil {
		return fmt.Errorf("pending child result attempt is invalid: %w", err)
	}
	if !found {
		return fmt.Errorf("pending child result attempt does not contain its exact observation")
	}
	return nil
}

// caller owns st.mu. No state is changed until the authoritative job revision
// is pinned and the pending entry is still held by the same exact lease.
func validatePendingCaptureProjection(st *childState, snapshot pendingCaptureSnapshot) error {
	obs := snapshot.Observation
	if prior, exists := st.resultForSourceLocked(obs.ChildWorkOriginID, obs.Source); exists && !reflect.DeepEqual(prior, obs) {
		return fmt.Errorf("projected child source conflicts with the pending observation")
	}
	if prior, exists := st.results[obs.ResultID]; exists && !reflect.DeepEqual(prior, obs) {
		return fmt.Errorf("projected child result conflicts with the pending observation")
	}
	return nil
}
