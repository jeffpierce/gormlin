package computeruse

import (
	"context"
	"log/slog"

	desktop "github.com/jeffpierce/gormlin/internal/computeruse"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func runSingle(ctx context.Context, authority desktopAuthority, owner desktop.Owner, done <-chan struct{}, callID string, request toolRequest, store *objects.Store) (tools.ToolResult, error) {
	var response desktop.Response
	var err error
	if request.Action == "status" {
		response.OK = true
	} else {
		response, err = authority.Execute(ctx, owner, done, request.Request)
	}
	if err != nil {
		return tools.ToolResult{}, err
	}

	var screenshot *screenshotInfo
	var images []tools.Block
	if request.Action == "screenshot" {
		screenshot, images = directScreenshotInfo(ctx, store, callID, request.WindowID, response)
	} else if stateChanging(request.Action) {
		if observeMode(request) == "none" {
			screenshot = skippedScreenshot("observe_disabled", "Screenshot observation was skipped because observe is none.")
		} else {
			screenshot, images = observeWindow(ctx, authority, owner, done, request.WindowID, callID, nil, store)
		}
	} else if request.Observe != nil && *request.Observe == "screenshot" {
		cause, message := "read_only_action", "This read-only action does not add another screenshot."
		if !readOnly(request.Action) {
			cause, message = "action_not_observable", "This action has no window-changing result to observe."
		}
		screenshot = skippedScreenshot(cause, message)
	}
	if request.Action != "screenshot" && screenshot != nil {
		logObservationReceipt(ctx, owner, callID, request.Action, observeMode(request), screenshot)
	}

	response.Screenshot = nil
	output := toolOutput{Result: viewOf(request.Action, response), State: authority.Status(), Screenshot: screenshot}
	// Observation failure is reported in the JSON result; it does not mean the
	// state-changing action failed and must not encourage the model to repeat it.
	isError := !response.OK
	return jsonToolResult(output, images, isError)
}

func logObservationReceipt(ctx context.Context, owner desktop.Owner, callID, action, observe string, screenshot *screenshotInfo) {
	slog.InfoContext(ctx, "computer use observation", "module", "computer_use", "receipt", true,
		"operation_id", owner.OperationID, "tool_call_id", callID, "action", action,
		"decision", screenshot.Status, "cause", screenshot.Cause, "window_id", screenshot.WindowID,
		"observe", observe)
}

func skippedScreenshot(cause, message string) *screenshotInfo {
	return &screenshotInfo{Status: "skipped", Cause: cause, Message: message}
}
