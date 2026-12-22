package exec

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/procspawn"
	"github.com/jeffpierce/gormlin/internal/sandbox"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

const (
	ToolName          = "exec"
	codeToolTimeout   = "ERR-TOOL-TIMEOUT"
	codeToolCancelled = "ERR-TOOL-CANCELLED"
	codeToolDenied    = "ERR-TOOL-DENIED"
)

// Params is the public exec.run input. With args non-empty, Command is
// invoked directly and Runtime is ignored; otherwise Runtime selects a shell
// from the runtime table.
type Params struct {
	Command        string   `json:"command"`
	Args           []string `json:"args,omitempty"`
	Runtime        string   `json:"runtime,omitempty"`
	Workdir        string   `json:"workdir,omitempty"`
	TimeoutSeconds int      `json:"timeout_seconds,omitempty"`
	Background     bool     `json:"background,omitempty"`
}

// Result is the JSON payload placed in the rich tool result's JSON block.
type Result struct {
	Command               string                      `json:"command"`
	Runtime               string                      `json:"runtime"`
	CWD                   string                      `json:"cwd"`
	Stdout                string                      `json:"stdout"`
	Stderr                string                      `json:"stderr"`
	ExitCode              int                         `json:"exit_code"`
	DurationMS            int64                       `json:"duration_ms"`
	Truncated             bool                        `json:"truncated"`
	Killed                bool                        `json:"killed"`
	ErrorCode             string                      `json:"error_code,omitempty"`
	Error                 string                      `json:"error,omitempty"`
	StdoutOriginalResult  *seam.ToolResultArtifactRef `json:"stdout_original_result,omitempty"`
	StderrOriginalResult  *seam.ToolResultArtifactRef `json:"stderr_original_result,omitempty"`
	OutputReadAction      string                      `json:"output_read_action,omitempty"`
	OutputRetentionNotice string                      `json:"output_retention_notice,omitempty"`
	rawStdout             string
	rawStderr             string
}

// Tool executes exec.run calls against one boot-resolved runtime table.
// Both fields are written once at New and never mutated, so concurrent Run
// calls need no lock (Table itself is immutable after ResolveAll).
type Tool struct {
	runtimes     Table
	resolveTable RuntimeTableResolver
	envWhitelist []string
	containers   *ContainerMode
	projectPwsh  ProjectPwsh
	// confiner sandboxes every child; nil only for Gormlin's own host-run
	// commands (the Claude Code installer), never for an agent's.
	confiner *sandbox.Confiner
}

// RuntimeTableResolver returns the runtime table for the live configuration:
// shipped runtimes resolved from PATH plus operator overrides from gormlin.json.
type RuntimeTableResolver func(context.Context) (Table, error)

// New constructs the exec tool over the boot-resolved runtime table
// (runtimes.go ResolveAll) and the operator's env whitelist. A zero Table is
// permitted: every runtime lookup then fails with the typed UnresolvedError,
// never a silently substituted shell.
func New(table Table, envWhitelist []string) *Tool {
	return &Tool{runtimes: table, envWhitelist: envWhitelist}
}

// NewWithRuntimeResolver is the production constructor: the table comes from
// the resolver on every call, so operator config edits apply to the next call.
func NewWithRuntimeResolver(resolve RuntimeTableResolver, envWhitelist []string, confiner *sandbox.Confiner) *Tool {
	return &Tool{resolveTable: resolve, envWhitelist: envWhitelist, confiner: confiner}
}

// WithContainerMode returns the tool with the container sandbox switch set.
func (t *Tool) WithContainerMode(mode *ContainerMode) *Tool {
	t.containers = mode
	return t
}

func (t *Tool) tableFor(ctx context.Context) (Table, error) {
	if t.resolveTable == nil {
		return t.runtimes, nil
	}
	return t.resolveTable(ctx)
}

// defaultRuntimeID mirrors Table.Default's platform rule, but callers go
// through Table.Get with it so an unresolved default still surfaces the
// typed UnresolvedError naming its config key instead of a zero Runtime.
func defaultRuntimeID() ID {
	if runtime.GOOS == "windows" {
		return Pwsh
	}
	return Bash
}

// Run executes one command. The timeout and cancellation context owns the
// child lifetime; on Windows its Cancel hook uses taskkill /T /F after placing
// the child in CREATE_NEW_PROCESS_GROUP (0x00000200). That combination is
// used instead of a Job Object because it needs no Windows-only dependency and
// works for both direct executables and shell runtimes.
func (t *Tool) Run(ctx context.Context, p Params) (Result, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if p.Background {
		return Result{}, backgroundUnavailable()
	}
	var err error
	p, err = normalizeForegroundTimeout(p)
	if err != nil {
		return Result{}, err
	}
	prepared, err := t.Prepare(ctx, p)
	if err != nil {
		return Result{}, err
	}

	if prepared.Release != nil {
		defer prepared.Release()
	}
	return t.runPrepared(ctx, p, prepared)
}

func (t *Tool) runPrepared(ctx context.Context, p Params, prepared Prepared) (Result, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if prepared.Spec.Confinement == seam.ConfineProject {
		return Result{}, projectRefusal(ctx, "job_launcher_required", "Project-mode commands need the job service", nil)
	}
	var timeout time.Duration
	if p.TimeoutSeconds > 0 {
		if p.TimeoutSeconds > int((1<<63-1)/int64(time.Second)) {
			return Result{}, fmt.Errorf("exec: timeout_seconds exceeds supported duration")
		}
		timeout = time.Duration(p.TimeoutSeconds) * time.Second
	}
	execCtx := ctx
	var cancel context.CancelFunc
	if timeout > 0 {
		execCtx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	cmd := procspawn.CommandContext(execCtx, prepared.Spec.Executable, prepared.Spec.Args...)
	cmd.Dir = prepared.Spec.Workdir
	cmd.Env = prepared.Spec.Env
	configureProcessTree(cmd, prepared.Spec.WindowsCommandLine)
	closeToken, err := confineCommand(cmd, prepared.Spec.Confinement)
	if err != nil {
		return Result{}, err
	}
	defer closeToken()
	if launch := prepared.Container; launch != nil {
		// Killing the runtime CLI does not stop the container; kill it first.
		defer launch.Release()
		hostCancel := cmd.Cancel
		cmd.Cancel = func() error {
			if err := launch.Kill(context.Background()); err != nil {
				slog.WarnContext(ctx, "sandbox.container.kill failed", "module", "tools.exec", "cause", err.Error())
			}
			if hostCancel != nil {
				return hostCancel()
			}
			return cmd.Process.Kill()
		}
	}

	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if check := operatorGrantBeforeLaunch(ctx); check != nil {
		if err := check(execCtx); err != nil {
			return Result{}, err
		}
	}
	slog.DebugContext(ctx, "exec.run start",
		slog.String("module", "tools.exec"),
		slog.String("runtime", prepared.Runtime), slog.String("cwd", prepared.CWD),
		slog.Int("timeout_seconds", p.TimeoutSeconds), slog.String("deadline_source", deadlineSource(p.TimeoutSeconds)))
	started := time.Now()
	var runErr error
	if start := func() { runErr = cmd.Start() }; prepared.Spec.OnLaunchThread != nil {
		prepared.Spec.OnLaunchThread(start)
	} else {
		start()
	}
	if runErr == nil {
		if prepared.Spec.OnStarted != nil {
			prepared.Spec.OnStarted(ctx, cmd.Process.Pid, seam.JobTarget{})
		}
		runErr = cmd.Wait()
	}
	duration := time.Since(started)

	modelDeadline := time.Time{}
	if timeout > 0 {
		modelDeadline = started.Add(timeout)
	}
	parentDeadline, hasParentDeadline := ctx.Deadline()
	modelTimeoutIsSource := timeout > 0 && (!hasParentDeadline || !parentDeadline.Before(modelDeadline))
	timedOut := modelTimeoutIsSource && errors.Is(execCtx.Err(), context.DeadlineExceeded)
	cancelled := execCtx.Err() != nil && !timedOut
	killed := timedOut || cancelled
	exitCode := 0
	if runErr != nil {
		exitCode = -1
		if cmd.ProcessState != nil {
			exitCode = cmd.ProcessState.ExitCode()
		}
	}
	stdoutText, stderrText := commandOutput(ctx, stdout.String(), stderr.String())
	result := Result{
		Command: p.Command, Runtime: prepared.Runtime, CWD: prepared.CWD,
		Stdout: truncateOutput(stdoutText), Stderr: truncateOutput(stderrText),
		ExitCode: exitCode, DurationMS: duration.Milliseconds(),
		Truncated: outputWasTruncated(stdoutText) || outputWasTruncated(stderrText),
		// Retained spill copies are the redacted text: no credential reaches an
		// artifact the model or a person can page through later.
		Killed: killed, rawStdout: stdoutText, rawStderr: stderrText,
	}
	if timedOut {
		result.ErrorCode = codeToolTimeout
		result.Error = fmt.Sprintf("%s: command exceeded the %d s foreground timeout", codeToolTimeout, p.TimeoutSeconds)
	} else if cancelled {
		result.ErrorCode = codeToolCancelled
		result.Error = codeToolCancelled + ": context cancelled"
	} else if runErr != nil {
		result.Error = runErr.Error()
	}

	pid := 0
	if cmd.Process != nil {
		pid = cmd.Process.Pid
	}
	containment, processGroupID := processDetails(cmd)
	processExitObserved := cmd.ProcessState != nil
	slog.InfoContext(ctx, "exec.run completed",
		slog.String("module", "tools.exec"), slog.String("runtime", prepared.Runtime),
		slog.String("cwd", prepared.CWD), slog.Int("timeout_seconds", p.TimeoutSeconds),
		slog.String("deadline_source", deadlineSource(p.TimeoutSeconds)),
		slog.String("containment", containment), slog.Int("pgid", processGroupID),
		slog.Int("pid", pid), slog.Bool("process_exit_observed", processExitObserved),
		slog.Int("exit_code", result.ExitCode), slog.Int64("duration_ms", result.DurationMS),
		slog.Bool("truncated", result.Truncated), slog.Bool("killed", result.Killed),
		slog.Bool("cancelled", cancelled), slog.Bool("timed_out", timedOut),
		slog.Bool("receipt", true))
	return result, nil
}

// Handler builds the registry-facing rich handler: decode and run,
// JSON result. It is exported separately from Register so the cmd wiring can
// wrap it (origin/workspace context stamping) before registration.
//
// Permission tier admission is performed once by the enclosing Registry.Run.
func deadlineSource(timeoutSeconds int) string {
	if timeoutSeconds > 0 {
		return "model"
	}
	return "none"
}

func Definition() tools.ToolDefinition {
	return tools.ToolDefinition{Name: ToolName, Description: execDescription(), InputSchema: execInputSchema()}
}
