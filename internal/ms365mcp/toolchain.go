package ms365mcp

import (
	"errors"
	"fmt"
	"os/exec"
)

// SetEnvironmentSource installs the hook that waits for the host's login-shell
// environment capture (macOS GUI apps start with a launchd PATH that lacks
// Homebrew) and returns a short description of where PATH came from. The
// preset never carries its own directory list.
func (m *Manager) SetEnvironmentSource(source func() string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.envSource = source
}

func (m *Manager) pathSource() string {
	if m.envSource == nil {
		return "process environment"
	}
	return m.envSource()
}

// toolchain is node and npm as the host's PATH resolves them right now.
type toolchain struct{ node, npm, pathSource string }

func (m *Manager) resolveToolchain(needNPM bool) (toolchain, error) {
	t := toolchain{pathSource: m.pathSource()}
	var err error
	if t.node, err = exec.LookPath("node"); err != nil {
		return t, fmt.Errorf("node_not_found: install Node.js 22 or newer; searched the PATH from the %s", t.pathSource)
	}
	if err := checkNodeVersion(t.node); err != nil {
		return t, err
	}
	if needNPM {
		if t.npm, err = exec.LookPath("npm"); err != nil {
			return t, errors.New("npm_not_found: install Node.js 22 or newer (it includes npm); searched the PATH from the " + t.pathSource)
		}
	}
	return t, nil
}
