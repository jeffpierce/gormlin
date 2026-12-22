//go:build linux

package sandbox

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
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

func (c *Confiner) wrap(l launchSpec, exe string, args []string) (wrapped, error) {
	if l.project != nil {
		path, err := trustedProjectBwrap()
		if err != nil {
			return wrapped{}, err
		}
		thread, err := projectLaunchThread()
		if err != nil {
			return wrapped{}, fmt.Errorf("%w: %v", ErrNoMechanism, err)
		}
		argv, release, err := projectBwrapArgs(l)
		if err != nil {
			return wrapped{}, err
		}
		if err := projectSandboxProbe(thread.run, path, l.workspace, append(argv, "/usr/bin/true")); err != nil {
			release()
			return wrapped{}, err
		}
		return wrapped{exe: path, args: append(append(argv, exe), args...), mechanism: "bwrap", release: release, launchThread: thread.run, socketGuard: thread.guard}, nil
	}
	bwrap, err := bwrapPath()
	if err != nil {
		return wrapped{}, err
	}
	return wrapped{exe: bwrap, args: bwrapArgs(l, exe, args), mechanism: "bwrap"}, nil
}

// The wrapper executes with host access while it enters the namespace. An
// agent-writable PATH entry must never be able to supply that wrapper.
func trustedProjectBwrap() (string, error) {
	path, err := exec.LookPath("bwrap")
	if err != nil || !filepath.IsAbs(path) {
		return "", fmt.Errorf("%w: an absolute bubblewrap executable is required", ErrNoMechanism)
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return "", fmt.Errorf("%w: resolve bubblewrap: %v", ErrNoMechanism, err)
	}
	for current := path; ; current = filepath.Dir(current) {
		info, err := os.Stat(current)
		if err != nil {
			return "", fmt.Errorf("%w: inspect bubblewrap: %v", ErrNoMechanism, err)
		}
		if info.Sys().(*syscall.Stat_t).Uid != 0 || info.Mode().Perm()&0o022 != 0 {
			return "", fmt.Errorf("%w: bubblewrap must be installed in a root-controlled path", ErrNoMechanism)
		}
		if current == "/" {
			return path, nil
		}
	}
}

// bwrapArgs binds / read-only (read-write for the full tier), binds the
// workspace, private temp and tool cache read-write, then hides the protected
// paths. A new PID namespace hides the host's /proc/<pid>/root from the child.
func bwrapArgs(l launchSpec, exe string, args []string) []string {
	root := "--ro-bind"
	if l.full {
		root = "--bind"
	}
	out := []string{"--die-with-parent", "--new-session", "--unshare-pid", root, "/", "/", "--proc", "/proc", "--dev", "/dev",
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
