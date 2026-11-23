package main

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/singleinstance"
)

const restartInstancePayload = "singleinstance:restart"

// The staged executable is the successor. It asks the old instance to quit
// using only the exact profile's local activation route, then waits for the
// same ownership lock that every ordinary windowed launch must acquire. The
// wait is bounded (launch_takeover.go): it logs its own progress to
// logs/restart-successor.log.jsonl and, if the owner never leaves, tells the
// person in a native message instead of exiting silently.
func claimRestartInstance(ctx context.Context, root string, log *slog.Logger) (*singleinstance.Holder, bool, error) {
	return claimRestartOrLaunch(ctx, root, log, takeoverMode{prefix: "app.restart", restart: true, payload: restartInstancePayload})
}
