package alerts

import "github.com/jeffpierce/gormlin/internal/statewatch"

// Subscribe returns a signal raised whenever the alert view may have changed:
// this store recorded or retired an event or wrote a preference or a delivery
// line (changed), or the owner of a derived source reported its own change
// (SourceChanged). The deliveries read the view once at start and then only
// when it is raised.
func (s *Store) Subscribe() *statewatch.Signal {
	return s.watch.Subscribe()
}

// SourceChanged reports that a source the alert list is derived from moved:
// the jobs home (held, failed and finished DAG runs, blocked goals), the
// schedules (a bad run) or the usage log (session-budget crossings). Composition calls it from those
// owners' own change reports.
func (s *Store) SourceChanged() {
	s.watch.WakeAll()
}
