//go:build unix

package appserver

import (
	"context"
	"errors"
	"github.com/jeffpierce/gormlin/internal/procspawn"
	"io"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/hostprocess"
	"github.com/jeffpierce/gormlin/internal/procgroup"
)

type unixProcessTree struct {
	pid           int
	identityValue ProcessIdentity
	stdin         io.Closer
	stdout        io.Closer
	stderr        io.Closer
	stderrDone    <-chan struct{}
	wait          chan error
	closed        bool
	closeErr      error
}

func (t *unixProcessTree) identity() ProcessIdentity { return t.identityValue }

func checkProcessTreeSupport(bool) error { return nil }

func attachProcessTree(_ *procspawn.Cmd, required bool) (processTree, error) {
	if required {
		return nil, &processTreeError{cause: "managed_launch_required"}
	}
	return nil, nil
}

func dialManaged(ctx context.Context, opts Options) (*Conn, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	started := time.Now()
	cmd := procspawn.Command(opts.CommandBinary, launchArgs(opts)...)
	cmd.Dir, cmd.Env, cmd.SysProcAttr = opts.Dir, append([]string(nil), opts.Env...), procgroup.Attr()
	stdin, stdout, stderr, err := startUnixStdio(cmd)
	if err != nil {
		logProcessTreeFailure(0, "startup", err)
		return nil, err
	}
	tree := &unixProcessTree{pid: cmd.Process.Pid, stdin: stdin, stdout: stdout, stderr: stderr}
	token, present, identityErr := hostprocess.CreationToken(tree.pid)
	tree.identityValue = ProcessIdentity{PID: tree.pid, CreationToken: token}
	wait := make(chan error, 1)
	tree.wait = wait
	c := newConn(opts, stdin, stdout)
	c.cmd, c.processTree = cmd, tree
	c.startStderr(stderr)
	tree.stderrDone = c.stderrDone
	if identityErr != nil || !present || token == "" {
		failure := &processTreeError{cause: "creation_token_unavailable", err: identityErr}
		closeErr := c.Close()
		c.logStartupFailure("identity", failure)
		return nil, errors.Join(failure, closeErr)
	}
	slog.Info("codex app-server process tree", "module", "provider.codex.process_tree", "phase", "start",
		"state", "group_created", "pid", tree.pid, "pgid", tree.pid, "elapsed_ms", time.Since(started).Milliseconds())
	if opts.OnProcessStarted != nil {
		if err := opts.OnProcessStarted(tree.identity()); err != nil {
			failure := &processTreeError{cause: "process_started_callback", err: err}
			closeErr := c.Close()
			c.logStartupFailure("identity_persist", failure)
			return nil, errors.Join(failure, closeErr)
		}
	}
	if err := c.handshake(ctx); err != nil {
		failure := &processTreeError{cause: "initialize_failed", err: err}
		closeErr := c.Close()
		c.logStartupFailure("handshake", failure)
		return nil, errors.Join(failure, closeErr)
	}
	return c, nil
}

func (t *unixProcessTree) close(cmd *procspawn.Cmd) error {
	if t.closed {
		return t.closeErr
	}
	t.closed = true
	started := time.Now()
	if t.stdin != nil {
		_ = t.stdin.Close()
	}
	ctx, cancel := context.WithTimeout(context.Background(), processTreeCleanupTimeout)
	defer cancel()
	// Reap during close, after normal stdout consumption has finished. This
	// prevents the direct-child zombie from masquerading as a surviving group.
	go func() { t.wait <- cmd.Wait() }()
	groupErr := procgroup.Terminate(ctx, t.pid, 3*time.Second)
	select {
	case <-t.wait:
	case <-ctx.Done():
		groupErr = errors.Join(groupErr, ctx.Err())
	}
	waitStderrDrain(t.stderrDone)
	_ = t.stdout.Close()
	_ = t.stderr.Close()
	if groupErr != nil {
		t.closeErr = &CleanupUncertainError{cause: "group_cleanup_pending", err: groupErr}
		logProcessTreeFailure(t.pid, "close", t.closeErr)
	}
	slog.Info("codex app-server process tree", "module", "provider.codex.process_tree", "phase", "close",
		"pid", t.pid, "pgid", t.pid, "state", map[bool]string{true: "cleanup_pending", false: "group_gone"}[t.closeErr != nil],
		"elapsed_ms", time.Since(started).Milliseconds())
	return t.closeErr
}
