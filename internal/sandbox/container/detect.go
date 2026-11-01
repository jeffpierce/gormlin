package container

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os/exec"
	"strings"
	"sync"
)

// Detection is the outcome of the latest runtime probe.
type Detection struct {
	// Runtime is "docker" or "podman" when Available.
	Runtime string
	// Path is the resolved runtime executable when Available.
	Path    string
	Version string
	// Available is false when no candidate answered; Cause then says why.
	Available bool
	Cause     string
}

// Manager owns runtime detection and builds container launches.
type Manager struct {
	log        *slog.Logger
	candidates []string
	mu         sync.RWMutex
	detection  Detection
	// pending maps a launched container name to its kill function until the
	// job Launcher claims the spec (or the caller releases it).
	pending sync.Map
}

// NewManager probes docker, then podman. Candidates replace that list (tests
// pass a fake runtime path). Call Refresh at boot and on an Admin refresh.
func NewManager(log *slog.Logger, candidates ...string) *Manager {
	if log == nil {
		log = slog.Default()
	}
	if len(candidates) == 0 {
		candidates = []string{"docker", "podman"}
	}
	return &Manager{log: log, candidates: candidates,
		detection: Detection{Cause: "container runtime has not been probed yet"}}
}

// Current returns the latest detection.
func (m *Manager) Current() Detection {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.detection
}

// Refresh probes each candidate with a bounded `version --format json`, keeps
// the first that answers, and logs the sandbox.container.detected or
// sandbox.container.unavailable receipt.
func (m *Manager) Refresh(ctx context.Context) Detection {
	var causes []string
	var found Detection
	for _, name := range m.candidates {
		path, err := exec.LookPath(name)
		if err != nil {
			causes = append(causes, name+": not found on PATH")
			continue
		}
		out, err := runTool(ctx, path, "version", "--format", "json")
		if err != nil {
			causes = append(causes, err.Error())
			continue
		}
		version, err := parseVersion(out)
		if err != nil {
			causes = append(causes, fmt.Sprintf("%s version: %v", path, err))
			continue
		}
		found = Detection{Runtime: runtimeName(name), Path: path, Version: version, Available: true}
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
			"cause", found.Cause, "receipt", true)
	}
	return found
}

func runtimeName(candidate string) string {
	if strings.Contains(strings.ToLower(candidate), "podman") {
		return "podman"
	}
	return "docker"
}

type versionSide struct{ Version string }

// parseVersion requires valid JSON and returns the server version, else the
// client version.
func parseVersion(out []byte) (string, error) {
	var doc struct{ Client, Server *versionSide }
	if err := json.Unmarshal(out, &doc); err != nil {
		return "", fmt.Errorf("answered with invalid JSON: %w", err)
	}
	for _, side := range []*versionSide{doc.Server, doc.Client} {
		if side != nil && side.Version != "" {
			return side.Version, nil
		}
	}
	return "", errors.New("answered without a version")
}
