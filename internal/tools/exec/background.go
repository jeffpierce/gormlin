package exec

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/sandbox"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	jobtools "github.com/jeffpierce/gormlin/internal/tools/jobs"
)

func backgroundUnavailable() error {
	return &jobtools.Error{Code: jobtools.CodeUnavailable, Message: "background command jobs are unavailable"}
}

// HandlerWithJobs shares command preparation and policy with foreground exec.
// Background admission returns the authority's actual receipt, never an exit.
func HandlerWithJobs(policy tools.Policy, table Table, envWhitelist []string, confiner *sandbox.Confiner, service seam.CommandJobs, retainers ...TextResultRetainer) tools.RichHandler {
	tool := New(table, envWhitelist)
	tool.confiner = confiner
	return handlerWithTool(policy, tool, service, firstRetainer(retainers))
}

// HandlerWithRuntimeResolver resolves the runtime table from the live
// configuration on every call.
//
// confiner is the OS sandbox every host-run child goes through; containers is
// the container mode switch, nil when no agent can be set to container mode;
// projectPwsh is Gormlin's own PowerShell for Project commands, nil off Windows.
func HandlerWithRuntimeResolver(policy tools.Policy, resolve RuntimeTableResolver, envWhitelist []string, confiner *sandbox.Confiner, containers *ContainerMode, projectPwsh ProjectPwsh, service seam.CommandJobs, retainers ...TextResultRetainer) tools.RichHandler {
	tool := NewWithRuntimeResolver(resolve, envWhitelist, confiner).WithContainerMode(containers)
	tool.projectPwsh = projectPwsh
	return handlerWithTool(policy, tool, service, firstRetainer(retainers))
}

func firstRetainer(retainers []TextResultRetainer) TextResultRetainer {
	if len(retainers) == 0 {
		return nil
	}
	return retainers[0]
}

func handlerWithTool(policy tools.Policy, tool *Tool, service seam.CommandJobs, retainer TextResultRetainer) tools.RichHandler {
	return func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		var p Params
		if err := json.Unmarshal(call.Arguments, &p); err != nil {
			return tools.ToolResult{}, fmt.Errorf("exec: invalid arguments: %w", err)
		}
		if !p.Background {
			var err error
			p, err = normalizeForegroundTimeout(p)
			if err != nil {
				return tools.ToolResult{}, err
			}
		}
		var producer seam.JobProducer
		origin := tools.OriginFromContext(ctx)
		if p.Background {
			if service == nil {
				return tools.ToolResult{}, backgroundUnavailable()
			}
			var err error
			producer, origin, err = jobtools.Producer(ctx, call)
			if err != nil {
				return tools.ToolResult{}, err
			}
		}
		prepared, err := tool.Prepare(ctx, p)
		if err != nil {
			return tools.ToolResult{}, err
		}
		// Preparation belongs to this caller until a dispatch function takes it.
		// This includes producer qualification failures before either admission.
		ownsPreparation := true
		defer func() {
			if ownsPreparation && prepared.Release != nil {
				prepared.Release()
			}
		}()
		var foreground seam.ForegroundCommandJobs
		var foregroundProducer seam.JobProducer
		var foregroundParent seam.JobParent
		if !p.Background && service != nil {
			var foregroundOK, sourcesOK bool
			foreground, foregroundOK = service.(seam.ForegroundCommandJobs)
			sources, ok := service.(seam.JobSourceAuthority)
			sourcesOK = ok
			if !foregroundOK || !sourcesOK {
				return tools.ToolResult{}, &jobtools.Error{Code: jobtools.CodeUnavailable, Message: "foreground command jobs are unavailable"}
			}
			foregroundProducer, foregroundParent, origin, err = qualifyProducer(ctx, sources, call)
			if err != nil {
				return tools.ToolResult{}, err
			}
		} else if p.Background && origin.Kind == "work" {
			sources, ok := service.(seam.JobSourceAuthority)
			if !ok {
				return tools.ToolResult{}, &jobtools.Error{Code: jobtools.CodeUnavailable, Message: "job source authority is unavailable"}
			}
			producer, _, origin, err = qualifyProducer(ctx, sources, call)
			if err != nil {
				return tools.ToolResult{}, err
			}
		}
		if !p.Background && service != nil {
			ownsPreparation = false
			return runForeground(ctx, service, foreground, foregroundProducer, foregroundParent, call, p, prepared, retainer)
		}
		if p.Background {
			ownsPreparation = false
			return startBackground(ctx, service, producer, p, prepared)
		}
		result, err := tool.runPrepared(ctx, p, prepared)
		if err != nil {
			return tools.ToolResult{}, err
		}
		retained := retainOutputStreams(ctx, retainer, result.rawStdout, result.rawStderr, false, false, false)
		result.StdoutOriginalResult, result.StderrOriginalResult = retained.Stdout, retained.Stderr
		result.OutputReadAction, result.OutputRetentionNotice = retained.ReadAction, retained.Notice
		encoded, err := tools.JSONResult(result)
		if err != nil {
			return tools.ToolResult{}, err
		}
		encoded.IsError = foregroundResultIsError(result)
		encoded.Failure = runFailure(result)
		return encoded, nil
	}
}

func foregroundResultIsError(result Result) bool {
	return result.ErrorCode != "" || result.Error != "" || result.ExitCode != 0
}

// BackgroundResult is the model-facing admission receipt. The retained Jobs
// authority owns the full command, producer, binding and later output records;
// jobs status/output are the explicit path to inspect them.
type BackgroundResult struct {
	JobID        seam.OpaqueID   `json:"job_id"`
	JobAttemptID seam.OpaqueID   `json:"job_attempt_id"`
	ReceiptID    seam.OpaqueID   `json:"receipt_id"`
	State        seam.JobState   `json:"job_state"`
	Outcome      seam.JobOutcome `json:"outcome,omitempty"`
	ReasonCode   string          `json:"reason_code,omitempty"`
	Notice       string          `json:"notice,omitempty"`
}

func compactBackground(admission seam.JobAdmission) BackgroundResult {
	return BackgroundResult{JobID: admission.Job.JobID, JobAttemptID: admission.Job.JobAttemptID,
		ReceiptID: admission.Job.ReceiptID, State: admission.Job.State,
		Outcome: admission.Job.Outcome, ReasonCode: admission.Job.ReasonCode}
}

func startBackground(ctx context.Context, service seam.CommandJobs, producer seam.JobProducer, p Params, prepared Prepared) (tools.ToolResult, error) {
	intent := seam.JobStartIntent{Producer: producer, Command: seam.JobCommand{
		Command: p.Command, Args: append([]string(nil), p.Args...), Runtime: p.Runtime, Workdir: p.Workdir,
		ResolvedRuntime: prepared.Runtime,
		Executable:      prepared.Executable, Argv: append([]string(nil), prepared.Argv...),
	}}
	slog.DebugContext(ctx, "background command admission requested", "module", "jobs", "operation_id", producer.OperationID,
		"tool_call_id", producer.ToolCallID, "conversation_id", producer.ConversationID, "config_revision", producer.ConfigRevision)
	spec := prepared.Spec
	spec.Release = prepared.Release
	spec.BeforeLaunch = operatorGrantBeforeLaunch(ctx)
	admission, err := service.Start(ctx, intent, spec)
	if err != nil {
		// Start refused before owning the process, so the folder is ours to free.
		if prepared.Release != nil {
			prepared.Release()
		}
		return tools.ToolResult{}, err
	}
	slog.InfoContext(ctx, "background command admission returned", "module", "jobs", "operation_id", producer.OperationID,
		"tool_call_id", producer.ToolCallID, "job_id", admission.Job.JobID, "job_attempt_id", admission.Job.JobAttemptID,
		"receipt_id", admission.Job.ReceiptID, "state", admission.Job.State)
	if p.TimeoutSeconds != 0 {
		slog.InfoContext(ctx, "background timeout ignored", "receipt", true, "module", "jobs",
			"operation_id", producer.OperationID, "tool_call_id", producer.ToolCallID, "job_id", admission.Job.JobID,
			"job_attempt_id", admission.Job.JobAttemptID, "receipt_id", admission.Job.ReceiptID, "timeout_seconds", p.TimeoutSeconds)
	}
	result := compactBackground(admission)
	if prepared.sharedGit != "" {
		// Its output is read later, without the boundary, so this is said now.
		result.Notice = sharedGitAdvice
	}
	return tools.JSONResult(result)
}
