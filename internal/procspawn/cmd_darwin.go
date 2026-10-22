//go:build darwin

package procspawn

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Cmd mirrors the exec.Cmd fields and methods Gormlin uses. Start spawns with
// posix_spawn; see the package doc for why.
type Cmd struct {
	Path         string
	Args         []string
	Env          []string
	Dir          string
	Stdin        io.Reader
	Stdout       io.Writer
	Stderr       io.Writer
	ExtraFiles   []*os.File
	SysProcAttr  *syscall.SysProcAttr
	Process      *os.Process
	ProcessState *os.ProcessState
	Err          error
	// Cancel runs when the CommandContext context is done; the default kills
	// the process, as exec.CommandContext does.
	Cancel    func() error
	WaitDelay time.Duration

	ctx         context.Context
	childFiles  []*os.File  // child ends, closed in the parent after spawn
	parentFiles []io.Closer // parent ends, closed once after Wait
	parentOnce  sync.Once
	copiers     []func() error
	copyErr     chan error
	waitDone    chan struct{}
	ctxErr      chan error
	started     time.Time
}

// Command mirrors exec.Command, including PATH lookup for bare names.
func Command(name string, arg ...string) *Cmd {
	c := &Cmd{Path: name, Args: append([]string{name}, arg...)}
	if !strings.Contains(name, "/") {
		if resolved, err := exec.LookPath(name); err != nil {
			c.Err = err
		} else {
			c.Path = resolved
		}
	}
	return c
}

// CommandContext mirrors exec.CommandContext.
func CommandContext(ctx context.Context, name string, arg ...string) *Cmd {
	if ctx == nil {
		panic("procspawn: nil Context")
	}
	c := Command(name, arg...)
	c.ctx = ctx
	c.Cancel = func() error { return c.Process.Kill() }
	return c
}

func (c *Cmd) environ() []string {
	if c.Env != nil {
		return c.Env
	}
	env := os.Environ()
	if c.Dir == "" {
		return env
	}
	out := env[:0:0]
	for _, kv := range env {
		if !strings.HasPrefix(kv, "PWD=") {
			out = append(out, kv)
		}
	}
	return append(out, "PWD="+c.Dir)
}

func (c *Cmd) spawnAttrs() (bool, int, error) { return spawnAttrs(c.SysProcAttr) }

func spawnAttrs(sp *syscall.SysProcAttr) (bool, int, error) {
	if sp == nil {
		return false, 0, nil
	}
	if sp.Setsid || sp.Setctty || sp.Noctty || sp.Foreground || sp.Credential != nil || sp.Chroot != "" || sp.Ptrace {
		return false, 0, errors.New("procspawn: unsupported SysProcAttr on darwin (only Setpgid/Pgid)")
	}
	return sp.Setpgid, sp.Pgid, nil
}

// Start spawns the process. Like exec.Cmd, a Start error leaves nothing to Wait for.
func (c *Cmd) Start() error {
	fail := func(err error) error {
		closeFiles(c.childFiles)
		c.childFiles = nil
		c.closeParents()
		return err
	}
	if c.Path == "" && c.Err == nil {
		c.Err = errors.New("exec: no command")
	}
	if c.Err != nil {
		return fail(c.Err)
	}
	if c.Process != nil {
		return errors.New("exec: already started")
	}
	if c.ctx != nil {
		if err := c.ctx.Err(); err != nil {
			return fail(err)
		}
	}
	setpgid, pgid, err := c.spawnAttrs()
	if err != nil {
		return fail(err)
	}
	fds, err := c.childDescriptors()
	if err != nil {
		return fail(err)
	}
	c.started = time.Now()
	pid, err := posixSpawn(c.Path, c.Args, c.environ(), c.Dir, fds, setpgid, pgid)
	closeFiles(c.childFiles)
	c.childFiles = nil
	if err != nil {
		observe(Event{Phase: "spawn_failed", Method: "posix_spawn", Executable: c.Path, Argc: len(c.Args), Setpgid: setpgid, Err: err.Error()})
		return fail(&os.PathError{Op: "posix_spawn", Path: c.Path, Err: err})
	}
	c.Process, _ = os.FindProcess(pid)
	observe(Event{Phase: "spawned", Method: "posix_spawn", Executable: c.Path, Argc: len(c.Args), Pid: pid, Setpgid: setpgid})
	c.copyErr = make(chan error, len(c.copiers))
	for _, fn := range c.copiers {
		go func(fn func() error) { c.copyErr <- fn() }(fn)
	}
	c.waitDone = make(chan struct{})
	if c.ctx != nil {
		c.ctxErr = make(chan error, 1)
		go c.watchContext()
	}
	return nil
}

func (c *Cmd) watchContext() {
	select {
	case <-c.waitDone:
		c.ctxErr <- nil
	case <-c.ctx.Done():
		var err error
		if c.Cancel != nil {
			err = c.Cancel()
		}
		if c.WaitDelay > 0 {
			timer := time.NewTimer(c.WaitDelay)
			select {
			case <-c.waitDone:
				timer.Stop()
			case <-timer.C:
				_ = c.Process.Kill()
				c.closeParents()
			}
		}
		if err == nil || errors.Is(err, os.ErrProcessDone) {
			err = c.ctx.Err()
		}
		c.ctxErr <- err
	}
}

// Wait waits for the process to exit and its I/O copying to finish.
func (c *Cmd) Wait() error {
	if c.Process == nil {
		return errors.New("exec: not started")
	}
	if c.ProcessState != nil {
		return errors.New("exec: Wait was already called")
	}
	state, err := c.Process.Wait()
	if err == nil && !state.Success() {
		err = &exec.ExitError{ProcessState: state}
	}
	c.ProcessState = state
	close(c.waitDone)
	if ctxErr := c.awaitContext(); err == nil && ctxErr != nil {
		err = ctxErr
	}
	if copyErr := c.awaitCopiers(); err == nil && copyErr != nil {
		err = copyErr
	}
	c.closeParents()
	if state != nil {
		ws, _ := state.Sys().(syscall.WaitStatus)
		observe(Event{Phase: "exited", Method: "posix_spawn", Executable: c.Path, Argc: len(c.Args), Pid: state.Pid(),
			ExitCode: state.ExitCode(), Signaled: ws.Signaled(), Elapsed: time.Since(c.started)})
	}
	return err
}

func (c *Cmd) awaitContext() error {
	if c.ctxErr == nil {
		return nil
	}
	return <-c.ctxErr
}

func (c *Cmd) awaitCopiers() error {
	var first error
	var timeout <-chan time.Time
	if c.WaitDelay > 0 {
		timer := time.NewTimer(c.WaitDelay)
		defer timer.Stop()
		timeout = timer.C
	}
	for range c.copiers {
		select {
		case err := <-c.copyErr:
			if first == nil && err != nil {
				first = err
			}
		case <-timeout:
			// Like exec.Cmd: stop waiting, close our pipe ends, and leave any
			// copier still blocked (copyErr is buffered, so it cannot leak a send).
			c.closeParents()
			if first == nil {
				first = exec.ErrWaitDelay
			}
			return first
		}
	}
	return first
}

// Run starts the command and waits for it.
func (c *Cmd) Run() error {
	if err := c.Start(); err != nil {
		return err
	}
	return c.Wait()
}
