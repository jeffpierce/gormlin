//go:build darwin

package procspawn

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"runtime"
)

// Output mirrors exec.Cmd.Output, including capturing up to 64 KiB of stderr
// into the returned *exec.ExitError when Stderr was unset.
func (c *Cmd) Output() ([]byte, error) {
	if c.Stdout != nil {
		return nil, errors.New("exec: Stdout already set")
	}
	var stdout bytes.Buffer
	c.Stdout = &stdout
	var stderr *boundedBuffer
	if c.Stderr == nil {
		stderr = &boundedBuffer{max: 64 << 10}
		c.Stderr = stderr
	}
	err := c.Run()
	if err != nil && stderr != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			exitErr.Stderr = stderr.buf.Bytes()
		}
	}
	return stdout.Bytes(), err
}

// CombinedOutput mirrors exec.Cmd.CombinedOutput.
func (c *Cmd) CombinedOutput() ([]byte, error) {
	if c.Stdout != nil || c.Stderr != nil {
		return nil, errors.New("exec: Stdout or Stderr already set")
	}
	var out bytes.Buffer
	c.Stdout, c.Stderr = &out, &out
	err := c.Run()
	return out.Bytes(), err
}

type boundedBuffer struct {
	buf bytes.Buffer
	max int
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	if room := b.max - b.buf.Len(); room > 0 {
		if len(p) > room {
			b.buf.Write(p[:room])
		} else {
			b.buf.Write(p)
		}
	}
	return len(p), nil
}

// StartProcess mirrors os.StartProcess (no PATH lookup) using posix_spawn.
// attr.Files[i] becomes child fd i; a nil entry leaves it closed.
func StartProcess(name string, argv []string, attr *os.ProcAttr) (*os.Process, error) {
	if attr == nil {
		attr = &os.ProcAttr{}
	}
	setpgid, pgid, err := spawnAttrs(attr.Sys)
	if err != nil {
		return nil, err
	}
	fds := make([]int, len(attr.Files))
	for i, f := range attr.Files {
		fds[i] = -1
		if f != nil {
			fds[i] = int(f.Fd())
		}
	}
	env := attr.Env
	if env == nil {
		env = os.Environ()
	}
	pid, err := posixSpawn(name, argv, env, attr.Dir, fds, setpgid, pgid)
	runtime.KeepAlive(attr.Files)
	if err != nil {
		observe(Event{Phase: "spawn_failed", Method: "posix_spawn", Executable: name, Argc: len(argv), Setpgid: setpgid, Err: err.Error()})
		return nil, &os.PathError{Op: "posix_spawn", Path: name, Err: err}
	}
	observe(Event{Phase: "spawned", Method: "posix_spawn", Executable: name, Argc: len(argv), Pid: pid, Setpgid: setpgid})
	return os.FindProcess(pid)
}
