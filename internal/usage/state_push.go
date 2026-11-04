package usage

import "github.com/jeffpierce/gormlin/internal/seam"

// SetStateChangeSink gives the store the sink its pushed views go through. A session-budget crossing makes
// a new alert event (the alert list derives them from the usage log), so it reports the alert view moved.
func (s *Store) SetStateChangeSink(sink seam.StateChangeSink) {
	s.SetBudgetObserver(func(BudgetCrossing) {
		sink.Changed(seam.StateTopicAlerts, seam.StateScopeGlobal, 0)
	})
}
