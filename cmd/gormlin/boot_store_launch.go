package main

import (
	"context"
	"log/slog"
)

// Windowed startup hands off the real chat store as soon as it is available.
// The returned drain cancels the store lifetime and joins every writer before
// the caller closes configuration, homes or the owning profile.
func bootStoresForLaunch(ctx context.Context, cancel context.CancelFunc, stages bootStoreStages, eager bool, log *slog.Logger) (bootStoresResult, *bootStoreHandoff, func(), *bootStageError) {
	if eager {
		stores, err := runBootStores(stages, log)
		bootClock.mark("stores-ready")
		return stores, nil, cancel, err
	}

	handoff := startBootStores(stages, log)
	drain := func() {
		cancel()
		handoff.join()
	}
	chat, err := handoff.waitChat(ctx)
	if err != nil {
		cancel()
		_, stageErr := handoff.join()
		if stageErr == nil {
			stageErr = &bootStageError{"transcript-authority", err}
		}
		return bootStoresResult{}, nil, cancel, stageErr
	}
	return bootStoresResult{transcripts: chat.transcripts, standing: chat.standing}, handoff, drain, nil
}
