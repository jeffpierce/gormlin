//go:build linux

package sandbox

import (
	"fmt"
	"os"
	"os/exec"
	"sync"
	"time"
)

var (
	probeOnce sync.Once
	probePath string
	probeErr  error
)

// bwrapPath finds bubblewrap and proves once that it can create a sandbox here
// (user namespaces can be disabled by the distribution).
func bwrapPath() (string, error) {
	probeOnce.Do(func() {
		path, err := exec.LookPath("bwrap")
		if err != nil {
			probeErr = fmt.Errorf("bubblewrap (bwrap) is not installed: %w", err)
			return
		}
		cmd := exec.Command(path, "--ro-bind", "/", "/", "--unshare-pid", "--proc", "/proc", "true")
		timer := time.AfterFunc(10*time.Second, func() {
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
		})
		out, err := cmd.CombinedOutput()
		timer.Stop()
		if err != nil {
			probeErr = fmt.Errorf("bubblewrap cannot create a sandbox here: %w: %s", err, out)
			return
		}
		probePath = path
	})
	return probePath, probeErr
}

func wrap(l launchSpec, exe string, args []string) (wrapped, error) {
	bwrap, err := bwrapPath()
	if err != nil {
		return wrapped{}, err
	}
	return wrapped{exe: bwrap, args: bwrapArgs(l, exe, args), mechanism: "bwrap"}, nil
}

// bwrapArgs binds / read-only (read-write for the full tier), binds the
// workspace, private temp and tool cache read-write, then hides the protected
// paths. A new PID namespace hides the host's /proc/<pid>/root from the child.
func bwrapArgs(l launchSpec, exe string, args []string) []string {
	root := "--ro-bind"
	if l.full {
		root = "--bind"
	}
	out := []string{"--die-with-parent", "--unshare-pid", root, "/", "/", "--proc", "/proc", "--dev", "/dev",
		"--bind", l.workspace, l.workspace, "--bind", l.temp, l.temp}
	if l.cache != "" {
		out = append(out, "--bind", l.cache, l.cache)
	}
	for _, m := range l.masked {
		if info, err := os.Stat(m); err == nil && info.IsDir() {
			out = append(out, "--tmpfs", m)
		} else {
			out = append(out, "--ro-bind", "/dev/null", m)
		}
	}
	out = append(out, "--", exe)
	return append(out, args...)
}
