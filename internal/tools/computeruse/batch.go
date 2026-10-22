package computeruse

import (
	"context"
	"log/slog"
	"time"

	desktop "github.com/jeffpierce/gormlin/internal/computeruse"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func runBatch(ctx context.Context, authority desktopAuthority, owner desktop.Owner, done <-chan struct{}, callID string, request toolRequest, store *objects.Store) (tools.ToolResult, error) {
	started := time.Now()
	observe := observeMode(request)
	if err := validateBatchRequest(request); err != nil {
		logBatchReceipt(ctx, owner, callID, len(request.Actions), 0, nil, "invalid_request", time.Since(started), observe, "rejected")
		return tools.ToolResult{}, errInvalidRequest
	}

	output := batchOutput{Steps: make([]stepOutcome, 0, len(request.Actions))}
	var images []tools.Block
	var stoppedAt *int
	var lastWindowID string
	var lastExplicitScreenshot *explicitScreenshot
	didAttemptStateChange := false
	stepFailure := false
	stepsExecuted := 0
	for index, supplied := range request.Actions {
		step := resolveBatchStep(request.Request, supplied)
		stepStarted := time.Now()
		response, err := authority.Execute(ctx, owner, done, step)
		stepsExecuted++
		if err != nil {
			response = desktop.Response{Cause: "authority_error", Message: "The action result is uncertain because the desktop authority returned an error.", EffectPossible: true}
		}
		if !response.OK && response.Cause == "" {
			response.Cause = "action_failed"
		}
		if !response.OK && response.Message == "" {
			response.Message = "The action did not complete."
		}
		outcome := outcomeFrom(index, step, response, time.Since(stepStarted).Milliseconds())
		if step.Action == "screenshot" {
			lastExplicitScreenshot = &explicitScreenshot{index: index, request: step, response: response}
		}
		output.Steps = append(output.Steps, outcome)
		if step.WindowID != "" {
			lastWindowID = step.WindowID
		}
		didAttemptStateChange = didAttemptStateChange || stateChanging(step.Action)
		if !response.OK {
			stoppedAt = intPointer(index)
			stepFailure = true
			break
		}
	}
	output.StoppedAt = stoppedAt
	if stoppedAt != nil {
		for index := *stoppedAt + 1; index < len(request.Actions); index++ {
			output.Steps = append(output.Steps, stepOutcome{Index: index, Action: request.Actions[index].Action,
				Cause: "not_executed_after_stop", Message: "This step was not run because an earlier step failed."})
		}
	}

	if observe == "none" {
		if lastExplicitScreenshot != nil {
			output.Screenshot, images = attachBatchScreenshot(ctx, store, callID, lastExplicitScreenshot, output, images)
		} else if didAttemptStateChange {
			output.Screenshot = skippedScreenshot("observe_disabled", "Screenshot observation was skipped because observe is none.")
		}
	} else if didAttemptStateChange {
		if lastExplicitScreenshot != nil && lastExplicitScreenshot.index == stepsExecuted-1 && lastExplicitScreenshot.response.OK {
			output.Screenshot, images = attachBatchScreenshot(ctx, store, callID, lastExplicitScreenshot, output, images)
		} else {
			shot, blocks := observeWindow(ctx, authority, owner, done, lastWindowID, callID, nil, store)
			output.Screenshot = shot
			images = append(images, blocks...)
		}
	} else if lastExplicitScreenshot != nil {
		output.Screenshot, images = attachBatchScreenshot(ctx, store, callID, lastExplicitScreenshot, output, images)
	} else if request.Observe != nil && *request.Observe == "screenshot" {
		output.Screenshot = skippedScreenshot("read_only_batch", "Read-only batch actions do not add a follow-up screenshot.")
	}

	cause := batchCause(output, stepFailure)
	decision := "completed"
	if stoppedAt != nil {
		decision = "stopped"
	} else if output.Screenshot != nil && output.Screenshot.Status == "failed" {
		decision = "observation_failed"
	} else if output.Screenshot != nil && output.Screenshot.Status == "skipped" && output.Screenshot.Cause != "observe_disabled" {
		decision = "observation_skipped"
	}
	logBatchReceipt(ctx, owner, callID, len(request.Actions), stepsExecuted, stoppedAt, cause, time.Since(started), observe, decision)
	result, err := jsonToolResult(toolOutput{Result: output, State: authority.Status()}, images, stepFailure)
	return result, err
}

type explicitScreenshot struct {
	index    int
	request  desktop.Request
	response desktop.Response
}

func attachBatchScreenshot(ctx context.Context, store *objects.Store, callID string, shot *explicitScreenshot, output batchOutput, images []tools.Block) (*screenshotInfo, []tools.Block) {
	index := shot.index
	info, blocks := directScreenshotInfo(ctx, store, screenshotFilename(callID, &index), shot.request.WindowID, shot.response)
	output.Steps[shot.index].Screenshot = info
	return info, append(images, blocks...)
}

func batchCause(output batchOutput, stepFailure bool) string {
	if stepFailure && output.StoppedAt != nil {
		cause := output.Steps[*output.StoppedAt].Cause
		if cause != "" {
			return cause
		}
	}
	if output.Screenshot != nil && output.Screenshot.Cause != "" {
		return output.Screenshot.Cause
	}
	for _, step := range output.Steps {
		if step.Screenshot != nil && step.Screenshot.Cause != "" {
			return step.Screenshot.Cause
		}
	}
	return "all_steps_succeeded"
}

func intPointer(value int) *int { return &value }

func logBatchReceipt(ctx context.Context, owner desktop.Owner, callID string, requested, executed int, stoppedAt *int, cause string, elapsed time.Duration, observe, decision string) {
	var stopped any
	if stoppedAt != nil {
		stopped = *stoppedAt
	}
	slog.InfoContext(ctx, "computer use batch", "module", "computer_use", "receipt", true,
		"operation_id", owner.OperationID, "tool_call_id", callID, "decision", decision,
		"steps_requested", requested, "steps_executed", executed, "stopped_at", stopped,
		"cause", cause, "total_elapsed_ms", elapsed.Milliseconds(), "observe", observe)
}
