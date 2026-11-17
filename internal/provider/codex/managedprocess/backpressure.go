package managedprocess

import (
	"context"
	"log/slog"
	"time"
)

// waitForConsumer holds the app-server reader until the consumer has taken
// the event. Output that arrives faster than it is read is ordinary: the
// waiting reader slows the app-server through its own output pipe, as any
// client of a stdio process does, and no turn on this process ends for it.
// The wait ends early only when the process is being closed.
func (p *Process) waitForConsumer(event Event, method string) bool {
	started := time.Now()
	select {
	case p.events <- event:
	case <-p.stopping:
		event.Release()
		return false
	}
	if p.log != nil && p.log.Enabled(context.Background(), slog.LevelDebug) {
		p.log.Debug("managed Codex reader waited for its consumer", "module", "provider.codex.managed",
			"home_id", p.affinity.HomeID, "method", method, "waited_us", time.Since(started).Microseconds(),
			"queue_capacity", cap(p.events))
	}
	return true
}
