package main

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/shell"
	"github.com/jeffpierce/gormlin/internal/statewatch"
)

// watchSources wakes the alert deliveries from the owners' own change reports
// instead of a clock. The alert list's derived sources report the alerts
// topic (the jobs home for DAG runs and blocked goals, the schedule store for
// a schedule's bad run, the usage log for
// session-budget crossings); whether a ceiling stopped dispatch moves with
// usage and with the ceiling rules (config). Explorer rebuilding the taskbar
// drops the badge overlay, so the badge is written again then.
func (d *alertDeliveries) watchSources(lifetime context.Context, hub *statewatch.Hub, sh *shell.Shell) {
	if d == nil {
		return
	}
	derived := hub.Subscribe(seam.StateTopicAlerts)
	ceilings := hub.Subscribe(seam.StateTopicUsage, seam.StateTopicConfig)
	go func() {
		defer derived.Close()
		defer ceilings.Close()
		for {
			select {
			case <-lifetime.Done():
				return
			case <-derived.C():
				d.store.SourceChanged()
			case <-ceilings.C():
				d.badge.CeilingsChanged()
			}
		}
	}()
	sh.OnTaskbarRecreated(d.badge.Reapply)
}
