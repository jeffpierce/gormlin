package computeruse

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobprocess"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	maxWorkerRequestBytes = 1 << 20
	maxWorkerOutputBytes  = 24 << 20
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
	mu               sync.Mutex
	cancel           context.CancelFunc
	process          seam.JobProcess
	requestPath      string
	starting         bool
	executing        bool
	cleanupIntent    bool
	cleanupPending   bool
	cleanupAttempted bool
	cleanupError     error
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

func (b *workerBackend) Execute(ctx context.Context, req Request) (result Response, resultErr error) {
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
	_ = b.retryPendingRuns()
	run := &workerRun{cancel: cancel, executing: true}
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
		run.mu.Lock()
		attempted := run.cleanupAttempted
		needsFileCleanup := run.process == nil && !run.starting && run.requestPath != ""
		run.mu.Unlock()
		if !attempted || needsFileCleanup {
			_, _, _ = b.settleWorkerRun(run, true)
		}
		run.mu.Lock()
		run.executing = false
		pending, cleanupErr := run.cleanupPending, run.cleanupError
		run.mu.Unlock()
		if pending {
			result.CleanupUnconfirmed = true
			if result.Cause == "" {
				result.Cause = "worker_cleanup_unresolved"
			}
			if cleanupErr == nil {
				cleanupErr = errors.New("computer helper cleanup remains unconfirmed")
			}
			resultErr = errors.Join(resultErr, cleanupErr)
		} else {
			b.removeSettledRun(run)
		}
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
	run.mu.Lock()
	run.requestPath = requestPath
	run.mu.Unlock()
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
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return Response{Cause: "backend_closed"}, errors.New("computer helper backend is closed")
	}
	run.mu.Lock()
	run.starting = true
	run.mu.Unlock()
	b.mu.Unlock()
	process, startErr := b.launcher.Start(callCtx, seam.JobProcessSpec{
		Executable: b.exe, Args: []string{"--computer-use-worker", requestPath},
		Workdir: filepath.Dir(b.exe),
	}, output.accept)
	run.mu.Lock()
	run.starting = false
	if process != nil {
		run.process = process
	}
	run.mu.Unlock()
	if process == nil {
		if startErr != nil {
			return Response{Cause: "worker_start_failed"}, startErr
		}
		return Response{Cause: "worker_start_failed"}, errors.New("computer helper was not created")
	}
	b.mu.Lock()
	closing := b.closed
	b.mu.Unlock()
	if closing {
		cancel()
	}
	if startErr != nil {
		_, cleanupErr, settled := b.settleWorkerRun(run, true)
		cause := "worker_start_unconfirmed"
		if !settled {
			cause = "worker_cleanup_unresolved"
		}
		return Response{Cause: cause, EffectPossible: mayHaveEffect(req.Action), CleanupUnconfirmed: !settled}, errors.Join(startErr, cleanupErr)
	}
	if err := callCtx.Err(); err != nil {
		_, cleanupErr, settled := b.settleWorkerRun(run, true)
		cause := "worker_cancelled"
		if !settled {
			cause = "worker_cleanup_unresolved"
		}
		return Response{Cause: cause, EffectPossible: mayHaveEffect(req.Action), CleanupUnconfirmed: !settled}, errors.Join(err, cleanupErr)
	}

	exit, waitErr := process.Wait(callCtx)
	cancelled := callCtx.Err() != nil
	overflow := output.overflowed()
	if cancelled || overflow || waitErr != nil {
		_, cleanupErr, settled := b.settleWorkerRun(run, true)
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
		responseCause := cause
		if !settled {
			responseCause = "worker_cleanup_unresolved"
		}
		response := Response{Cause: responseCause, EffectPossible: mayHaveEffect(req.Action), CleanupUnconfirmed: !settled}
		response.Message += b.debugDiagnostic(ctx, output.stderrBytes())
		return response, errors.Join(waitErr, cleanupErr, contextError(cause, ctx, callCtx))
	}
	_, cleanupErr, settled := b.settleWorkerRun(run, false)
	if !settled || !validWorkerExit(exit) {
		cause := "worker_exit_unconfirmed"
		response := Response{Cause: cause, EffectPossible: mayHaveEffect(req.Action), CleanupUnconfirmed: !settled}
		if !settled {
			response.Cause = "worker_cleanup_unresolved"
		}
		if settled && exit.RootExited && exit.RootExitCode != nil && *exit.RootExitCode != 0 {
			cause = "native_worker_exit_failed"
			response.Cause = cause
			response.Message = fmt.Sprintf("computer helper exited with code %d", *exit.RootExitCode)
			response.Message += b.debugDiagnostic(callCtx, output.stderrBytes())
		}
		return response, errors.Join(cleanupErr, errors.New(response.Cause))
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
	b.retainWorkerTrace(callCtx, &response, output.stderrBytes())
	return response, nil
}

func (b *workerBackend) Close() error {
	b.mu.Lock()
	b.closed = true
	runs := make([]*workerRun, 0, len(b.active))
	for run := range b.active {
		run.cancel()
		runs = append(runs, run)
	}
	b.mu.Unlock()
	for _, run := range runs {
		_, _, _ = b.settleWorkerRun(run, true)
	}
	b.wg.Wait()
	b.mu.Lock()
	remaining := make([]*workerRun, 0, len(b.active))
	for run := range b.active {
		remaining = append(remaining, run)
	}
	b.mu.Unlock()
	var errs []error
	for _, run := range remaining {
		_, cleanupErr, settled := b.settleWorkerRun(run, true)
		if settled {
			b.removeSettledRun(run)
		} else if cleanupErr != nil {
			errs = append(errs, cleanupErr)
		}
	}
	return errors.Join(errs...)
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
