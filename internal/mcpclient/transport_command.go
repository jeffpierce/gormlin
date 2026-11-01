package mcpclient

import (
	"context"
	"fmt"
	"io"
	"syscall"
	"time"

	"github.com/jeffpierce/gormlin/internal/procspawn"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// terminateDuration mirrors go-sdk v1.8.0 mcp/cmd.go defaultTerminateDuration.
const terminateDuration = 5 * time.Second

// commandTransport starts an MCP stdio server through procspawn (posix_spawn
// on macOS, never fork) and speaks newline-delimited JSON over its pipes. It
// replaces mcp.CommandTransport, which starts an *exec.Cmd itself.
type commandTransport struct {
	command *procspawn.Cmd
	// stopContainer, when set, force-stops the container behind the runtime
	// CLI before the CLI itself is signalled or killed.
	stopContainer func()
}

// Connect mirrors go-sdk v1.8.0 mcp/cmd.go CommandTransport.Connect (lines 27-44).
func (t *commandTransport) Connect(ctx context.Context) (mcp.Connection, error) {
	stdout, err := t.command.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stdin, err := t.command.StdinPipe()
	if err != nil {
		return nil, err
	}
	if err := t.command.Start(); err != nil {
		return nil, err
	}
	// Close the connection by closing stdin, not stdout.
	transport := &mcp.IOTransport{Reader: io.NopCloser(stdout), Writer: &commandStdin{cmd: t.command, stdin: stdin, stopContainer: t.stopContainer}}
	return transport.Connect(ctx)
}

// commandStdin is the write half; its Close performs the shutdown sequence of
// go-sdk v1.8.0 mcp/cmd.go pipeRWC.Close (lines 63-100).
type commandStdin struct {
	cmd           *procspawn.Cmd
	stdin         io.WriteCloser
	stopContainer func()
}

func (s *commandStdin) Write(p []byte) (int, error) { return s.stdin.Write(p) }

// Close closes stdin, waits terminateDuration for exit, then SIGTERM (if
// deliverable) and waits again, then Kill and waits once more.
func (s *commandStdin) Close() error {
	if err := s.stdin.Close(); err != nil {
		return fmt.Errorf("closing stdin: %v", err)
	}
	resChan := make(chan error, 1)
	go func() { resChan <- s.cmd.Wait() }()
	wait := func() (error, bool) {
		select {
		case err := <-resChan:
			return err, true
		case <-time.After(terminateDuration):
		}
		return nil, false
	}
	if err, ok := wait(); ok {
		return err
	}
	if s.stopContainer != nil {
		s.stopContainer()
	}
	if err := s.cmd.Process.Signal(syscall.SIGTERM); err == nil {
		if err, ok := wait(); ok {
			return err
		}
	}
	if err := s.cmd.Process.Kill(); err != nil {
		return err
	}
	if err, ok := wait(); ok {
		return err
	}
	return fmt.Errorf("unresponsive subprocess")
}
