//go:build darwin

package loginenv

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/exec"

	"github.com/jeffpierce/gormlin/internal/procspawn"
	"path/filepath"
	"time"

	"github.com/jeffpierce/gormlin/internal/procgroup"
)

const (
	maxOutputBytes = 1024 * 1024
	maxErrorBytes  = 4 * 1024
)

func Start(ctx context.Context, logger *slog.Logger, credentialCandidates []string, onApplied func(Status)) *Capture {
	shell := os.Getenv("SHELL")
	capture := newCapture(shell, logger, onApplied)
	if _, set := os.LookupEnv("TERM"); set {
		capture.log.Info("login shell environment skipped", "module", "cli", "reason", "terminal_launch")
		capture.finish(Status{State: "skipped", Shell: shell, Cause: "terminal_launch", ExitCode: -1})
		return capture
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		capture.finish(Status{State: "cancelled", Shell: shell, Cause: "capture_cancelled", ExitCode: -1})
		return capture
	}
	if !filepath.IsAbs(shell) {
		capture.finish(Status{State: "failed", Shell: shell, Cause: "login_shell_unavailable", ExitCode: -1})
		return capture
	}
	go captureLoginEnvironment(ctx, capture, shell, credentialCandidates)
	return capture
}

func captureLoginEnvironment(ctx context.Context, capture *Capture, shell string, credentialCandidates []string) {
	begin, end, err := captureMarkers()
	if err != nil {
		capture.finish(Status{State: "failed", Shell: shell, Cause: "capture_markers_unavailable", ExitCode: -1})
		return
	}
	commandText := "printf '%s' '" + begin + "'; /usr/bin/env -0; printf '%s' '" + end + "'"
	nullInput, err := os.Open(os.DevNull)
	if err != nil {
		capture.finish(Status{State: "failed", Shell: shell, Cause: "stdin_unavailable", ExitCode: -1})
		return
	}
	defer nullInput.Close()

	stdout := &boundedOutput{limit: maxOutputBytes + 1}
	stderr := &boundedOutput{limit: maxErrorBytes}
	command := procspawn.CommandContext(ctx, shell, "-l", "-i", "-c", commandText)
	command.Stdin, command.Stdout, command.Stderr = nullInput, stdout, stderr
	command.SysProcAttr = procgroup.Attr()
	command.WaitDelay = 5 * time.Second
	command.Cancel = func() error {
		if command.Process == nil {
			return os.ErrProcessDone
		}
		return procgroup.Terminate(context.Background(), command.Process.Pid, 100*time.Millisecond)
	}
	if err := command.Start(); err != nil {
		clear(stdout.data)
		clear(stderr.data)
		capture.finish(Status{State: "failed", Shell: shell, Cause: "login_shell_start_failed", ExitCode: -1})
		return
	}
	runErr := command.Wait()
	clear(stderr.data)
	defer clear(stdout.data)
	if ctx.Err() != nil {
		capture.finish(Status{State: "cancelled", Shell: shell, Cause: "capture_cancelled", ExitCode: -1})
		return
	}
	if runErr != nil {
		status := Status{State: "failed", Shell: shell, Cause: "login_shell_failed", ExitCode: -1}
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			status.ExitCode = exitErr.ExitCode()
		}
		capture.finish(status)
		return
	}
	if stdout.overflow || len(stdout.data) > maxOutputBytes {
		capture.finish(Status{State: "failed", Shell: shell, Cause: "capture_output_too_large", ExitCode: 0})
		return
	}
	entries, err := parseEnvironment(stdout.data, begin, end)
	if err != nil {
		capture.finish(Status{State: "failed", Shell: shell, Cause: "capture_output_unusable", ExitCode: 0})
		return
	}
	merged, err := mergeEnvironment(entries, credentialCandidates)
	if err != nil {
		capture.finish(Status{State: "failed", Shell: shell, Cause: "environment_merge_failed", ExitCode: 0})
		return
	}
	clear(stdout.data)
	capture.finish(Status{State: "applied", Shell: shell, ExitCode: 0, Added: merged.added,
		PathEntriesAdded: merged.pathEntriesAdded, CredentialNames: merged.credentialNames})
}

func captureMarkers() (string, string, error) {
	var token [12]byte
	if _, err := rand.Read(token[:]); err != nil {
		return "", "", err
	}
	marker := hex.EncodeToString(token[:])
	return "__GORMLIN_LOGIN_ENV_BEGIN_" + marker + "__", "__GORMLIN_LOGIN_ENV_END_" + marker + "__", nil
}

func parseEnvironment(output []byte, begin, end string) (map[string][]byte, error) {
	start := bytes.Index(output, []byte(begin))
	if start < 0 {
		return nil, io.ErrUnexpectedEOF
	}
	start += len(begin)
	relativeEnd := bytes.Index(output[start:], []byte(end))
	if relativeEnd < 0 {
		return nil, io.ErrUnexpectedEOF
	}
	data := output[start : start+relativeEnd]
	entries := make(map[string][]byte)
	for _, pair := range bytes.Split(data, []byte{0}) {
		if len(pair) == 0 {
			continue
		}
		key, value, ok := bytes.Cut(pair, []byte{'='})
		if !ok || len(key) == 0 || bytes.Contains(value, []byte{0}) {
			return nil, io.ErrUnexpectedEOF
		}
		entries[string(key)] = value
	}
	return entries, nil
}

type boundedOutput struct {
	data     []byte
	limit    int
	overflow bool
}

func (b *boundedOutput) Write(p []byte) (int, error) {
	remaining := b.limit - len(b.data)
	if remaining > 0 {
		if len(p) > remaining {
			b.data = append(b.data, p[:remaining]...)
			b.overflow = true
		} else {
			b.data = append(b.data, p...)
		}
	} else if len(p) > 0 {
		b.overflow = true
	}
	return len(p), nil
}

var _ io.Writer = (*boundedOutput)(nil)
