package managedbroker

import "github.com/jeffpierce/gormlin/internal/provider/codex/managedprocess"

// A control for an existing process must reach that exact process even when its
// executable has been removed by an updater. A new process resolves the current
// installation. The ordinary full process key still validates account and home.
func (c *Coordinator) launcherFor(s Spec) (*managedprocess.Launcher, error) {
	if s.Kind != "dispatch" && s.Kind != "model-discovery" {
		c.mu.Lock()
		for key, b := range c.brokers {
			if b.closing || b.launcher == nil {
				continue
			}
			owner := b.threads[s.ThreadID]
			if owner == nil || owner.spec.OperationID != s.OperationID {
				continue
			}
			candidate, err := c.validate(s, b.launcher)
			if err == nil && candidate == key {
				launcher := b.launcher
				c.mu.Unlock()
				return launcher, nil
			}
		}
		c.mu.Unlock()
	}
	return c.launcher.Snapshot()
}
