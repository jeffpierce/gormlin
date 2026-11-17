package conversation

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/depwait"
)

// globalWorkSlow is when a work-count read is long enough that its stages are
// logged without any debug module: the read is meant to be a memory lookup.
const globalWorkSlow = time.Second

// globalWorkClock times the stages of one work-count read. Each stage is also
// reported to the lane that runs the read, so a lane hold names it.
type globalWorkClock struct {
	ctx            context.Context
	started, since time.Time
	parts          []string
}

func startGlobalWorkClock(ctx context.Context) *globalWorkClock {
	now := time.Now()
	return &globalWorkClock{ctx: ctx, started: now, since: now}
}

func (c *globalWorkClock) stage(name string) {
	now := time.Now()
	elapsed := now.Sub(c.since)
	c.since = now
	c.parts = append(c.parts, fmt.Sprintf("%s=%dms", name, elapsed.Milliseconds()))
	depwait.Record(c.ctx, "global work: "+name, elapsed)
}

func (c *globalWorkClock) finish(log *slog.Logger) {
	total := time.Since(c.started)
	if total < globalWorkSlow || log == nil {
		return
	}
	log.Warn("global work read slow", "module", "conversation", "total_ms", total.Milliseconds(),
		"stages", strings.Join(c.parts, " "),
		"effect", "the work count, and every window read queued behind it on its lane, waited this long")
}
