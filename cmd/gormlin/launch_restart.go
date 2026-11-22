package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/singleinstance"
)

const restartInstancePayload = "singleinstance:restart"
const restartProfileDeadline = 30 * time.Second

// The staged executable is the successor. It asks the old instance to quit
// using only the exact profile's local activation route, then waits for the
// same ownership lock that every ordinary windowed launch must acquire.
func claimRestartInstance(ctx context.Context, root string, log *slog.Logger) (*singleinstance.Holder, bool, error) {
	started := time.Now()
	deadline := started.Add(restartProfileDeadline)
	requested := false
	for {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		holder, err := singleinstance.Acquire(root, log)
		if err != nil {
			return nil, false, fmt.Errorf("claim restart profile: %w", err)
		}
		if holder.Primary() {
			log.Info("app.restart.profile_acquired", "module", "singleinstance", "receipt", true,
				"root_key", holder.Names().Key, "prior_quit_requested", requested, "elapsed_ms", time.Since(started).Milliseconds())
			return holder, false, nil
		}
		if holder.Role() == singleinstance.RoleUnsupported {
			_ = holder.Close()
			return nil, false, errors.New("restart requires supported data-root ownership")
		}
		_ = holder.Close()
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return nil, false, errors.New("restart timed out waiting for the running app to release the profile")
		}
		if !requested {
			err = singleinstance.Forward(root, restartInstancePayload, min(remaining, forwardDeadline), log)
			if err == nil {
				requested = true
				log.Info("app.restart.forwarded", "module", "singleinstance", "receipt", true,
					"root_key", holder.Names().Key, "decision", "await_profile_release")
			} else if !errors.Is(err, singleinstance.ErrNoPrimary) {
				return nil, false, fmt.Errorf("forward restart to profile owner: %w", err)
			}
		}
		select {
		case <-ctx.Done():
			return nil, false, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}
