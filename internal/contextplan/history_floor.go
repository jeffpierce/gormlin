package contextplan

import (
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/contextsummary"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ErrHistoryBelowFloor refuses a history read after a saved summary
// (Transcript.HistoryFloor > 0) when the request does not apply a usable
// summary covering that floor. Sending it would leave out turns that were
// never read, with nothing standing in for them.
var ErrHistoryBelowFloor = errors.New("history was read after a saved summary this request does not apply")

// HistoryFloorCovered says whether projecting h with cp accounts for every
// turn h left unread. A history read in full is always covered.
func HistoryFloorCovered(h seam.Transcript, cp *seam.ContextCheckpoint) bool {
	if h.HistoryFloor <= 0 {
		return true
	}
	if cp == nil || !contextsummary.Read(cp.Method, cp.Summary).Usable() {
		return false
	}
	return cp.CoveredGeneration >= h.HistoryFloor
}

func historyFloorError(h seam.Transcript, cp *seam.ContextCheckpoint) error {
	covered := "none"
	if cp != nil {
		covered = fmt.Sprintf("generation %d (%s)", cp.CoveredGeneration, cp.ID)
	}
	return fmt.Errorf("%w: turns through generation %d were not read; summary applied: %s", ErrHistoryBelowFloor, h.HistoryFloor, covered)
}
