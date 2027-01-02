package container

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
)

// Detection is the outcome of the latest runtime probe.
type Detection struct {
	// Runtime is "docker" or "podman" when a CLI was found: either the ready
	// runtime, or the installed CLI whose engine did not answer.
	Runtime string
	// Path is the resolved runtime executable when a CLI was found.
	Path    string
	Version string
	// Available is false when no candidate answered; Cause then says why.
	Available bool
	Cause     string
}

// Manager owns runtime detection and builds container launches.
type Manager struct {
	log       *slog.Logger
	mu        sync.RWMutex
	detection Detection
	// pending maps a launched container name to its kill function until the
	// job Launcher claims the spec (or the caller releases it).
	pending sync.Map
}

// runtimeOrder is the fixed probe order: docker first, then podman.
var runtimeOrder = []string{"docker", "podman"}

// NewManager builds the detector for the fixed docker-then-podman order.
// Call Refresh at boot and on an Admin refresh.
func NewManager(log *slog.Logger) *Manager {
	if log == nil {
		log = slog.Default()
	}
	return &Manager{log: log,
		detection: Detection{Cause: "container runtime has not been probed yet"}}
}

// Current returns the latest detection.
func (m *Manager) Current() Detection {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.detection
}

// Refresh probes docker, then podman, with a bounded `version --format json`.
// The first runtime whose CLI is installed decides the result: if its engine
// is not ready the detection stays unavailable with that CLI's path and cause,
// and the next runtime is not tried, so an outage never silently moves
// confinement to a different engine. Only a missing binary moves on. Malformed
// output and cancellation fail closed.
func (m *Manager) Refresh(ctx context.Context) Detection {
	var causes []string
	var found Detection
	for _, name := range runtimeOrder {
		if err := ctx.Err(); err != nil {
			causes = append(causes, fmt.Sprintf("%s: not probed: %v", name, err))
			break
		}
		path, err := runtimePath(name)
		if err != nil {
			causes = append(causes, err.Error())
			continue
		}
		found = Detection{Runtime: name, Path: path}
		out, err := runTool(ctx, path, "version", "--format", "json")
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				err = fmt.Errorf("%s version: %w", path, ctxErr)
			}
			causes = append(causes, err.Error())
			break
		}
		version, err := parseVersion(name, out)
		if err != nil {
			causes = append(causes, fmt.Sprintf("%s version: %v", path, err))
			break
		}
		found.Version, found.Available = version, true
		break
	}
	if !found.Available {
		found.Cause = strings.Join(causes, "; ")
	}
	m.mu.Lock()
	m.detection = found
	m.mu.Unlock()
	if found.Available {
		m.log.InfoContext(ctx, "sandbox.container.detected", "module", "sandbox.container",
			"runtime", found.Runtime, "path", found.Path, "version", found.Version, "receipt", true)
	} else {
		m.log.InfoContext(ctx, "sandbox.container.unavailable", "module", "sandbox.container",
			"runtime", found.Runtime, "path", found.Path, "cause", found.Cause, "receipt", true)
	}
	return found
}

type versionSide struct{ Version string }

// parseVersion requires valid JSON and checks readiness per runtime. Docker
// is ready only with a Server.Version (an engine answered). Podman accepts a
// local Client.Version without a server. Malformed output or a missing
// version fails closed.
func parseVersion(runtime string, out []byte) (string, error) {
	var doc struct{ Client, Server *versionSide }
	if err := json.Unmarshal(out, &doc); err != nil {
		return "", fmt.Errorf("answered with invalid JSON: %w", err)
	}
	if doc.Client == nil && doc.Server == nil {
		return "", errors.New("answered without a version")
	}
	if runtime == "docker" {
		if doc.Server != nil && doc.Server.Version != "" {
			return doc.Server.Version, nil
		}
		return "", errors.New("docker answered without Server.Version (is the Docker engine running?)")
	}
	for _, side := range []*versionSide{doc.Server, doc.Client} {
		if side != nil && side.Version != "" {
			return side.Version, nil
		}
	}
	return "", errors.New("answered without a version")
}
