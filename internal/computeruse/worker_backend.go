package computeruse

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobprocess"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	maxWorkerRequestBytes = 1 << 20
	maxWorkerOutputBytes  = 24 << 20
	workerCleanupWait     = 8 * time.Second
	workerDefaultDeadline = 15 * time.Second
	maxWorkerStderrBytes  = 64 << 10
)

type workerBackend struct {
	mu           sync.Mutex
	closed       bool
	active       map[*workerRun]struct{}
	wg           sync.WaitGroup
	exe          string
	dataRoot     string
	log          *slog.Logger
	diagnosticMu sync.Mutex
	launcher     seam.JobProcessLauncher
}

type workerRun struct {
	cancel  context.CancelFunc
	process seam.JobProcess
}

// NewWorkerBackend creates a fresh contained helper process for each native
// request. The helper receives only a private bounded request-file path.
func NewWorkerBackend(executable, dataRoot string, log *slog.Logger) Backend {
	if log == nil {
		log = slog.Default()
	}
	return &workerBackend{exe: executable, dataRoot: dataRoot, log: log.With("module", "computer"),
		launcher: jobprocess.NewWithOptions(log, jobprocess.Options{GuardLogPath: filepath.Join(dataRoot, "logs", "jobguard.log.jsonl")}), active: make(map[*workerRun]struct{})}
}

func (b *workerBackend) Execute(ctx context.Context, req Request) (Response, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return Response{Cause: "cancelled"}, err
	}
	if b.exe == "" || b.dataRoot == "" || !filepath.IsAbs(b.exe) || !filepath.IsAbs(b.dataRoot) {
		return Response{Cause: "worker_configuration_invalid"}, errors.New("computer helper configuration is invalid")
	}
	callCtx, cancel := context.WithTimeout(ctx, requestDeadline(req))
	run := &workerRun{cancel: cancel}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		cancel()
		return Response{Cause: "backend_closed"}, errors.New("computer helper backend is closed")
	}
	b.wg.Add(1)
	b.active[run] = struct{}{}
	b.mu.Unlock()
	defer func() {
		cancel()
		b.mu.Lock()
		delete(b.active, run)
		b.mu.Unlock()
		b.wg.Done()
	}()

	request, err := encodeBoundedRequest(req)
	if err != nil {
		return Response{Cause: "request_too_large"}, err
	}
	requestPath, err := writePrivateRequest(b.dataRoot, request)
	if err != nil {
		return Response{Cause: "request_file_unavailable"}, err
	}
	defer os.Remove(requestPath)
	if err := callCtx.Err(); err != nil {
		return Response{Cause: "cancelled"}, err
	}

	output := newWorkerOutput()
	go func() {
		select {
		case <-output.overflow:
			cancel()
		case <-callCtx.Done():
		}
	}()
	process, startErr := b.launcher.Start(callCtx, seam.JobProcessSpec{
		Executable: b.exe, Args: []string{"--computer-use-worker", requestPath},
		Workdir: filepath.Dir(b.exe),
	}, output.accept)
	if process == nil {
		if startErr != nil {
			return Response{Cause: "worker_start_failed"}, startErr
		}
		return Response{Cause: "worker_start_failed"}, errors.New("computer helper was not created")
	}
	b.mu.Lock()
	run.process = process
	closing := b.closed
	b.mu.Unlock()
	if closing {
		cancel()
	}
	if startErr != nil {
		exit, cleanupErr := finishWorkerProcess(process, true)
		return Response{Cause: "worker_start_unconfirmed", EffectPossible: mayHaveEffect(req.Action), CleanupUnconfirmed: !exit.GroupEmpty}, errors.Join(startErr, cleanupErr)
	}
	if err := callCtx.Err(); err != nil {
		exit, cleanupErr := finishWorkerProcess(process, true)
		return Response{Cause: "worker_cancelled", EffectPossible: mayHaveEffect(req.Action), CleanupUnconfirmed: !exit.GroupEmpty}, errors.Join(err, cleanupErr)
	}

	exit, waitErr := process.Wait(callCtx)
	cancelled := callCtx.Err() != nil
	overflow := output.overflowed()
	if cancelled || overflow || waitErr != nil {
		exit, cleanupErr := finishWorkerProcess(process, true)
		cause := "worker_observation_failed"
		if overflow {
			cause = "worker_output_limit"
		} else if ctx.Err() != nil {
			cause = "worker_cancelled"
		} else if deadline, ok := callCtx.Deadline(); ok && !time.Now().Before(deadline) {
			cause = "worker_timeout"
		} else if callCtx.Err() != nil {
			cause = "worker_cancelled"
		}
		return Response{Cause: cause, EffectPossible: mayHaveEffect(req.Action), CleanupUnconfirmed: !exit.GroupEmpty}, errors.Join(waitErr, cleanupErr, contextError(cause, ctx, callCtx))
	}
	closeErr := process.Close()
	finalExit, finalWaitErr := waitWorkerProcess(process)
	if finalExit.GroupEmpty {
		exit = finalExit
	}
	waitErr = finalWaitErr
	if waitErr != nil || closeErr != nil || !validWorkerExit(exit) {
		cause := "worker_exit_unconfirmed"
		response := Response{Cause: cause, EffectPossible: mayHaveEffect(req.Action), CleanupUnconfirmed: !exit.GroupEmpty}
		if exit.RootExited && exit.RootExitCode != nil && *exit.RootExitCode != 0 {
			cause = "native_worker_exit_failed"
			response.Cause = cause
			response.Message = fmt.Sprintf("computer helper exited with code %d", *exit.RootExitCode)
			response.Message += b.debugDiagnostic(callCtx, output.stderrBytes())
		}
		return response, errors.Join(waitErr, closeErr, errors.New(cause))
	}
	if output.overflowed() {
		return Response{Cause: "worker_output_limit", EffectPossible: mayHaveEffect(req.Action)}, errors.New("computer helper output exceeded its limit")
	}
	response, err := decodeWorkerResponse(output.stdoutBytes())
	if err != nil {
		response := Response{Cause: "worker_response_invalid", EffectPossible: mayHaveEffect(req.Action), Message: "computer helper returned an invalid response"}
		response.Message += b.debugDiagnostic(callCtx, output.stderrBytes())
		return response, err
	}
	return response, nil
}

func (b *workerBackend) Close() error {
	b.mu.Lock()
	b.closed = true
	processes := make([]seam.JobProcess, 0, len(b.active))
	for run := range b.active {
		run.cancel()
		if run.process != nil {
			processes = append(processes, run.process)
		}
	}
	b.mu.Unlock()
	for _, process := range processes {
		_ = process.Terminate(context.Background())
	}
	b.wg.Wait()
	return nil
}

func finishWorkerProcess(process seam.JobProcess, terminate bool) (seam.JobProcessExit, error) {
	var errs []error
	if terminate {
		if err := process.Terminate(context.Background()); err != nil {
			errs = append(errs, err)
		}
	}
	exit, waitErr := waitWorkerProcess(process)
	if waitErr != nil {
		errs = append(errs, waitErr)
	}
	if err := process.Close(); err != nil {
		errs = append(errs, err)
	}
	finalExit, finalWaitErr := waitWorkerProcess(process)
	if finalExit.GroupEmpty || !exit.GroupEmpty {
		exit = finalExit
	}
	waitErr = finalWaitErr
	if waitErr != nil {
		errs = append(errs, waitErr)
	}
	return exit, errors.Join(errs...)
}

func waitWorkerProcess(process seam.JobProcess) (seam.JobProcessExit, error) {
	ctx, cancel := context.WithTimeout(context.Background(), workerCleanupWait)
	defer cancel()
	return process.Wait(ctx)
}

func validWorkerExit(exit seam.JobProcessExit) bool {
	return exit.RootExited && exit.RootExitCode != nil && *exit.RootExitCode == 0 && exit.GroupEmpty && exit.OutputDrainComplete
}

func contextError(cause string, parent, call context.Context) error {
	if cause == "worker_cancelled" {
		if err := parent.Err(); err != nil {
			return err
		}
		return context.Canceled
	}
	if cause == "worker_timeout" {
		if err := call.Err(); err != nil {
			return err
		}
		return context.DeadlineExceeded
	}
	if call.Err() != nil {
		return context.Canceled
	}
	return errors.New(cause)
}

func mayHaveEffect(action string) bool {
	switch action {
	case "windows", "inspect", "screenshot", "status", "window_rect":
		return false
	default:
		return true
	}
}
