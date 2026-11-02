package main

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/sandbox/container"
)

// containerRuntimeBridge is Admin's view of the shared container runtime
// detection: the panel reads the last probe and can re-run it live.
type containerRuntimeBridge struct{ manager *container.Manager }

func newContainerRuntimeBridge(log *slog.Logger) bridge.ContainerRuntime {
	return containerRuntimeBridge{manager: sharedContainerManager(log)}
}

func (b containerRuntimeBridge) Detected() bridge.ContainerRuntimeState {
	return runtimeState(b.manager.Current())
}

func (b containerRuntimeBridge) Refresh(ctx context.Context) bridge.ContainerRuntimeState {
	return runtimeState(b.manager.Refresh(ctx))
}

func runtimeState(d container.Detection) bridge.ContainerRuntimeState {
	return bridge.ContainerRuntimeState{Runtime: d.Runtime, Path: d.Path, Version: d.Version, Available: d.Available, Cause: d.Cause}
}
