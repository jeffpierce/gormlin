//go:build windows

package appserver

import (
	"context"
	"errors"
)

func dialManaged(ctx context.Context, opts Options) (*Conn, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	tree, stdin, stdout, stderr, err := startManagedProcess(opts)
	if err != nil {
		logProcessTreeFailure(0, "startup", err)
		return nil, err
	}
	c := newConn(opts, stdin, stdout)
	c.processTree = tree
	c.startStderr(stderr)
	tree.stderrDone = c.stderrDone
	if opts.OnProcessStarted != nil {
		if err := opts.OnProcessStarted(tree.identity()); err != nil {
			closeErr := c.Close()
			c.logStartupFailure("identity_persist", &processTreeError{cause: "process_started_callback", err: err})
			if closeErr != nil {
				return nil, errors.Join(err, closeErr)
			}
			return nil, err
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
