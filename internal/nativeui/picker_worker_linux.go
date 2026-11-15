//go:build linux

package nativeui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const pickerWorkerArg = "--gormlin-native-picker-worker"

var pickerWorkerSlot = make(chan struct{}, 1)

type pickerRequest struct {
	Version   int
	Owner     uintptr
	OwnerPID  uint32
	Initial   string
	Directory bool
}
type pickerResponse struct {
	Version      int
	Path         string
	Cancelled    bool
	Cause        seam.RefusalCause
	Failure      string
	InvalidOwner bool
}

// Native bus/display handshakes can block inside third-party drivers. Isolate
// their entire lifetime, not just the dialog, in one owned and reaped process.
func portalPick(ctx context.Context, owner uintptr, title, initial string, directory bool) (string, bool, error) {
	if err := contextCause(ctx); err != nil {
		return "", true, err
	}
	if owner == 0 || uint64(owner) > uint64(^uint32(0)) {
		return "", false, portalFailure("owner", ErrInvalidOwner)
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	select {
	case pickerWorkerSlot <- struct{}{}:
		defer func() { <-pickerWorkerSlot }()
	case <-ctx.Done():
		return "", true, contextCause(ctx)
	}
	executable, err := os.Executable()
	if err != nil {
		return "", false, portalFailure("worker", err)
	}
	raw, err := json.Marshal(pickerRequest{1, owner, uint32(os.Getpid()), initial, directory})
	if err != nil {
		return "", false, portalFailure("worker", err)
	}
	cmd := exec.CommandContext(ctx, executable, pickerWorkerArg)
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	// Give the portal Close path a short grace period, then kill/reap a stuck
	// handshake. Slot release happens only after Run joins the owned process.
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 2 * time.Second
	cmd.Stdin = bytes.NewReader(raw)
	out := &pickerBuffer{limit: 256 * 1024}
	diagnostics := &pickerBuffer{limit: 8192}
	cmd.Stdout = out
	cmd.Stderr = diagnostics
	started := time.Now()
	runErr := cmd.Run()
	slog.Info("native picker worker settled", "module", "shell", "owner", owner, "directory", directory, "elapsed_ms", time.Since(started).Milliseconds(), "process_error", runErr)
	if ctx.Err() != nil {
		return "", true, contextCause(ctx)
	}
	var reply pickerResponse
	decoder := json.NewDecoder(bytes.NewReader(out.Bytes()))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&reply); err != nil {
		return "", false, portalFailure("worker_protocol", err)
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF || reply.Version != 1 || (reply.Cancelled && (reply.Path != "" || reply.Failure != "")) || (reply.Failure != "" && reply.Path != "") {
		return "", false, portalFailure("worker_protocol", errors.New("invalid picker response"))
	}
	if reply.Failure != "" {
		if reply.InvalidOwner {
			return "", false, portalFailure("owner", ErrInvalidOwner)
		}
		return "", false, pickError("portal", reply.Cause, errors.New(reply.Failure))
	}
	if runErr != nil {
		return "", false, portalFailure("worker", runErr)
	}
	if !reply.Cancelled && reply.Path == "" {
		return "", false, portalFailure("worker_protocol", ErrInvalidSelection)
	}
	return reply.Path, reply.Cancelled, nil
}

// WorkerMain is dispatched before CEF, configuration or shell initialization.
func WorkerMain(args []string, stdin io.Reader, stdout, stderr io.Writer) (bool, int) {
	if len(args) == 0 || args[0] != pickerWorkerArg {
		return false, 0
	}
	if len(args) != 1 {
		return true, 2
	}
	var request pickerRequest
	decoder := json.NewDecoder(io.LimitReader(stdin, 256*1024))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&request) != nil || request.Version != 1 || request.Owner == 0 || request.OwnerPID != uint32(os.Getppid()) {
		return true, 2
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return true, 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	title := PurposeCodexExecutable.title()
	if request.Directory {
		title = "Choose a workspace folder"
	}
	path, cancelled, err := portalPickNative(ctx, request.Owner, request.OwnerPID, title, request.Initial, request.Directory)
	reply := pickerResponse{Version: 1, Path: path, Cancelled: cancelled}
	if err != nil {
		reply.Path = ""
		reply.Cancelled = false
		reply.Cause = seam.RefusalDependencyUnavailable
		reply.Failure = err.Error()
		reply.InvalidOwner = errors.Is(err, ErrInvalidOwner)
		var classified *PickError
		if errors.As(err, &classified) {
			reply.Cause = classified.Cause
		}
	}
	if json.NewEncoder(stdout).Encode(reply) != nil {
		return true, 1
	}
	return true, 0
}
