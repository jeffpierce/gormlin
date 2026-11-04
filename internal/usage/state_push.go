package usage

import "github.com/jeffpierce/gormlin/internal/seam"

type usageSinkBox struct{ sink seam.StateChangeSink }

// SetStateChangeSink gives the store the sink its pushed views go through. A session-budget crossing makes a new
// alert event (the alert list derives them from the usage log), and an attempt change moves the usage summary.
func (s *Store) SetStateChangeSink(sink seam.StateChangeSink) {
	s.usageSink.Store(&usageSinkBox{sink: sink})
	s.SetBudgetObserver(func(BudgetCrossing) {
		sink.Changed(seam.StateTopicAlerts, seam.StateScopeGlobal, 0)
	})
}

// changed reports that a usage attempt changed, which moves the usage summary the page reads.
func (s *Store) changed() {
	if box := s.usageSink.Load(); box != nil && box.sink != nil {
		box.sink.Changed(seam.StateTopicUsage, seam.StateScopeGlobal, 0)
	}
}
