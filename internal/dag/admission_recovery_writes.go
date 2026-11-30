package dag

import (
	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// recoveryWrites is what one admission recovery wrote before it returned.
// Restoring a child assignment is a write in the conversation store, apart
// from the run writes: when the read-back or the run save after it fails, the
// restored assignment is still committed (or unknown, when its create failed
// and may have landed), and the event must say so rather than report no effect.
type recoveryWrites struct {
	runs        int  // run writes: settled reservations and recovered admissions
	assignments int  // child assignments this recovery created
	uncertain   bool // a child assignment create failed and may have landed
}

func (w recoveryWrites) committed() bool { return w.runs > 0 || w.assignments > 0 }

func (w *recoveryWrites) assignment(e seam.EffectState) {
	switch e {
	case seam.EffectCommitted:
		w.assignments++
	case seam.EffectUnknown:
		w.uncertain = true
	}
}

func (w recoveryWrites) count(u *diag.Unit) {
	u.Count("admissions_recovered", int64(w.runs))
	u.Count("child_assignments_restored", int64(w.assignments))
}

// settle ends u for a recovery that failed with err (settlePass). An
// assignment create that may have landed leaves the effect unknown.
func (w recoveryWrites) settle(u *diag.Unit, err error) {
	settlePass(u, seam.PhaseReconciliation, w.committed(), err)
	if w.uncertain {
		u.SetEffect(seam.EffectUnknown)
	}
}
