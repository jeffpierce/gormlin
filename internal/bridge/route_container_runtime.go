package bridge

import (
	"context"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Admin's Security panel shows the detected container runtime and re-runs
// detection on demand.
const (
	SchemaContainerRuntime        = "gormlin.sandbox.container_runtime.v1"
	SchemaContainerRuntimeRefresh = "gormlin.sandbox.container_runtime_refresh.v1"
)

// ContainerRuntime is the sandbox manager's detection, as the panel sees it.
type ContainerRuntime interface {
	// Detected reads the latest probe without running one.
	Detected() ContainerRuntimeState
	// Refresh re-runs detection live and logs its receipt.
	Refresh(ctx context.Context) ContainerRuntimeState
}

// ContainerRuntimeState is one detection result. Cause is set when not Available.
type ContainerRuntimeState struct {
	Runtime   string `json:"runtime"`
	Path      string `json:"path"`
	Version   string `json:"version"`
	Available bool   `json:"available"`
	Cause     string `json:"cause"`
}

func init() {
	schemaTable[KindQuery][SchemaContainerRuntime] = struct{}{}
	schemaTable[KindCommand][SchemaContainerRuntimeRefresh] = struct{}{}
	schemaTable[KindReply][SchemaContainerRuntime] = struct{}{}
	schemaTable[KindReply][SchemaContainerRuntimeRefresh] = struct{}{}
}

func (r *Router) routeContainerRuntime(env Envelope, deps Deps, log *slog.Logger) {
	if deps.Containers == nil || deps.Lanes == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Container runtime detection is unavailable.", log)
		return
	}
	refresh := env.SchemaVersion == SchemaContainerRuntimeRefresh
	lane := seam.LaneDiagnostic
	if refresh {
		lane = seam.LaneCommand
	}
	ok, rejection := deps.Lanes.Submit(lane, env.CorrelationID, func(ctx context.Context) {
		state := deps.Containers.Detected()
		if refresh {
			// Detection shells out to the runtime CLI; each probe is bounded.
			probeCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			state = deps.Containers.Refresh(probeCtx)
			log.Info("container runtime refresh requested from Admin", "module", "bridge", "receipt", true,
				"correlation_id", env.CorrelationID, "available", state.Available, "runtime", state.Runtime, "cause", state.Cause)
		}
		kind, payload := Outbound(KindReply, env.SchemaVersion, env.CorrelationID, state)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}
