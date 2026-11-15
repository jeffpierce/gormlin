package conversation

import (
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// rolloverEvidenceError distinguishes unavailable evidence from a permanent
// child-source refusal. The underlying read/validation cause remains visible.
type rolloverEvidenceError struct{ cause error }

func (e rolloverEvidenceError) Error() string { return e.cause.Error() }
func (e rolloverEvidenceError) Unwrap() error { return e.cause }

// rolloverReadIssueLocked requires hub.mu. An unreadable transcript can hide
// any predecessor, so it makes every successor lookup uncertain, even when a
// different link is present. It does not prevent unrelated host startup.
func rolloverReadIssueLocked(id seam.OpaqueID) error {
	if err := hub.rolloverErrors[id]; err != nil {
		return rolloverEvidenceError{cause: fmt.Errorf("rollover evidence for %s is unavailable: %w", id, err)}
	}
	if hub.rolloverScanErr != nil {
		return rolloverEvidenceError{cause: fmt.Errorf("rollover evidence is incomplete; successor identity cannot be confirmed: %w", hub.rolloverScanErr)}
	}
	return nil
}

// A global enumeration or an operation-only absent lookup cannot attribute
// an omitted damaged link to one particular conversation.
func rolloverAllEvidenceIssueLocked() error {
	if hub.rolloverScanErr != nil {
		return rolloverReadIssueLocked("")
	}
	for id := range hub.rolloverErrors {
		return rolloverReadIssueLocked(id)
	}
	return nil
}
