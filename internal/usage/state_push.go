package usage

import "github.com/jeffpierce/gormlin/internal/seam"

type usageSinkBox struct{ sink seam.StateChangeSink }

// SetStateChangeSink gives the store the sink its pushed views go through. A session-budget crossing makes a new
// alert event (the alert list derives them from the usage log), and an attempt change moves the usage summary.
func (s *Store) SetStateChangeSink(sink seam.StateChangeSink) {
	s.usageSink.Store(&usageSinkBox{sink: sink})
	// A committed publication may predate bridge composition. Invalidate once
	// when attached so the first live reader always sees the newest snapshot.
	s.budgetChanged()
}

// The existing sink coalesces without blocking on a UI read. No observer or
// goroutine is created by a committed configuration consumer.
func (s *Store) budgetChanged() {
	if box := s.usageSink.Load(); box != nil && box.sink != nil {
		box.sink.Changed(seam.StateTopicUsage, seam.StateScopeGlobal, 0)
		box.sink.Changed(seam.StateTopicAlerts, seam.StateScopeGlobal, 0)
	}
}

// changed reports that a usage attempt changed, which moves the usage summary the page reads.
func (s *Store) changed() {
	if box := s.usageSink.Load(); box != nil && box.sink != nil {
		box.sink.Changed(seam.StateTopicUsage, seam.StateScopeGlobal, 0)
	}
}
