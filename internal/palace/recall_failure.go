package palace

import (
	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// recallPageFailure ends a call whose page could not be shaped. The unit
// derives cancelled, timeout or failed from err and keeps err as its cause.
func (s *RecallService) recallPageFailure(unit *diag.Unit, database string, err error) (seam.PalaceRecallPage, error) {
	recallDone(unit, database, 0, "", "", "failed", "recall_page_failed")
	return seam.PalaceRecallPage{}, err
}
