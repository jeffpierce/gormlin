package subscriptioncomparison

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/usagelog"
)

// loadLocked folds the charge evidence out of the usage log, once, on the first
// read or write of the evidence. It used to run in NewStore, which replayed the
// whole usage log (300 ms on a 37 MB month, after the usage store's own replay)
// before the first chat could paint, for a panel the chat does not show. The
// caller holds s.mu; RecordCharge loads before it appends, so an appended
// charge is never both replayed and appended.
func (s *Store) loadLocked() {
	if s.loaded || s.log == nil {
		return
	}
	s.loaded = true
	started := time.Now()
	s.log.Replay(func(line usagelog.Line) {
		if line.Kind == usagelog.KindCharge && line.Charge != nil {
			s.evidence = append(s.evidence, *line.Charge)
		}
	})
	s.slog.Info("subscription comparison: charge evidence loaded", "module", "subscriptioncomparison", "charges", len(s.evidence),
		"elapsed_ms", time.Since(started).Milliseconds(), "trigger", "first_use")
}
