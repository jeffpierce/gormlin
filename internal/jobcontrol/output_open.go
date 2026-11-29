package jobcontrol

import (
	"context"
	"time"
)

// outputOpenTimeout bounds opening a job's output: a few durable writes. The
// job's own lifetime (stop, foreground deadline, shutdown) ends the wait.
const outputOpenTimeout = 2 * time.Minute

func outputOpenContext(launchCtx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(launchCtx, outputOpenTimeout)
}
