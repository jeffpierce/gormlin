package bridge

import (
	"log/slog"
	"time"
)

// logUsageReply records one answered usage query. The panel asks on every push,
// so a normal reply is Debug; a slow one (slowJobsReadMS, the same bar a Jobs
// read uses) is Info with cause slow_read_ms. A failed query has its own Warn
// ("usage query failed") before it reaches here.
func logUsageReply(log *slog.Logger, started time.Time, fields ...any) {
	if time.Since(started).Milliseconds() >= slowJobsReadMS {
		log.Info("usage query reply", append(fields, "cause", "slow_read_ms")...)
		return
	}
	log.Debug("usage query reply", fields...)
}
