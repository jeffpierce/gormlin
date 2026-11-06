//go:build linux

package cef

import (
	"fmt"
	"log/slog"
)

// LogValue keeps process-check meaning legible with the production text logger.
func (s linuxCEFChildScan) LogValue() slog.Value {
	targets := make([]slog.Attr, 0, len(s.Targets))
	for i, target := range s.Targets {
		targets = append(targets, slog.Group(fmt.Sprintf("target_%d", i+1),
			"pid", target.PID,
			"start_tick", target.StartTick,
			"state", target.State,
			"role", target.Role,
		))
	}
	return slog.GroupValue(
		slog.Int("live", s.Live),
		slog.Int("zombies", s.Zombies),
		slog.Int("zygotes", s.Zygotes),
		slog.Int("other_live", s.OtherLive),
		slog.Int("job_guards", s.JobGuards),
		slog.Int("unidentified", s.Unidentified),
		slog.Bool("truncated", s.Truncated),
		slog.Attr{Key: "targets", Value: slog.GroupValue(targets...)},
	)
}
