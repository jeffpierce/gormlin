//go:build unix

package jobprocess

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"

	"github.com/jeffpierce/gormlin/internal/jobguard"
	"github.com/jeffpierce/gormlin/internal/procspawn"
)

type guardClient struct {
	mu      sync.Mutex
	path    string
	log     *slog.Logger
	input   io.WriteCloser
	started bool
}

func newGuardClient(path string, log *slog.Logger) *guardClient {
	return &guardClient{path: path, log: log}
}

func (g *guardClient) add(pgid int) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := g.startLocked(); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(g.input, "add %d\n", pgid); err != nil {
		return fmt.Errorf("guard registration write failed")
	}
	g.log.Debug("job guard registration", "module", "jobs", "op", "add", "pgid", pgid)
	return nil
}

func (g *guardClient) del(pgid int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.input == nil {
		return
	}
	if _, err := fmt.Fprintf(g.input, "del %d\n", pgid); err != nil {
		g.log.Warn("job guard registration failed", "module", "jobs", "op", "del", "pgid", pgid, "cause", "guard input unavailable", "effect", "crash guard keeps a stale group entry")
		return
	}
	g.log.Debug("job guard registration", "module", "jobs", "op", "del", "pgid", pgid)
}

func (g *guardClient) startLocked() error {
	if g.started && g.input != nil {
		return nil
	}
	if strings.TrimSpace(g.path) == "" {
		return fmt.Errorf("guard log path is not configured")
	}
	logFile, err := os.OpenFile(filepath.Clean(g.path), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("guard log unavailable")
	}
	executable, err := os.Executable()
	if err != nil {
		logFile.Close()
		return fmt.Errorf("host executable unavailable")
	}
	command := procspawn.Command(executable, jobguard.WorkerArg)
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.Stdout, command.Stderr = io.Discard, logFile
	input, err := command.StdinPipe()
	if err != nil {
		logFile.Close()
		return fmt.Errorf("guard pipe unavailable")
	}
	if err := command.Start(); err != nil {
		input.Close()
		logFile.Close()
		return fmt.Errorf("guard process start failed")
	}
	logFile.Close()
	g.input, g.started = input, true
	g.log.Info("job guard started", "module", "jobs", "guard_pid", command.Process.Pid, "log_path", g.path)
	go func() {
		_ = command.Wait()
		g.mu.Lock()
		g.input = nil
		g.mu.Unlock()
	}()
	return nil
}
