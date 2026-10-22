package computeruse

import (
	"context"

	desktop "github.com/jeffpierce/gormlin/internal/computeruse"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func observeWindow(ctx context.Context, authority desktopAuthority, owner desktop.Owner, done <-chan struct{}, windowID, callID string, stepIndex *int, store *objects.Store) (*screenshotInfo, []tools.Block) {
	if windowID == "" {
		return &screenshotInfo{Status: "skipped", Cause: "window_id_missing", Message: "No screenshot was taken because this action did not name a window_id."}, nil
	}
	response, err := authority.Execute(ctx, owner, done, desktop.Request{Action: "screenshot", WindowID: windowID})
	if err != nil {
		return &screenshotInfo{Status: "failed", Cause: "screenshot_action_failed", Message: "The action result is available, but the follow-up screenshot failed: " + err.Error(), WindowID: windowID}, nil
	}
	if !response.OK {
		cause := response.Cause
		if cause == "" {
			cause = "screenshot_action_failed"
		}
		message := response.Message
		if message == "" {
			message = "The follow-up screenshot could not be captured."
		}
		return &screenshotInfo{Status: "failed", Cause: cause, Message: message, WindowID: windowID}, nil
	}
	if len(response.Screenshot) == 0 {
		return &screenshotInfo{Status: "failed", Cause: "screenshot_missing_image", Message: "The screenshot action succeeded but returned no image.", WindowID: windowID}, nil
	}
	filename := screenshotFilename(callID, stepIndex)
	block, coordinates, cause := attachScreenshot(ctx, store, filename, response.Screenshot)
	if cause != "" {
		message := "The screenshot was captured but could not be attached to this result."
		if cause == "screenshot_png_invalid" {
			message = "The screenshot was captured but could not be prepared for display."
		}
		return &screenshotInfo{Status: "failed", Cause: cause, Message: message, WindowID: windowID}, nil
	}
	return &screenshotInfo{Status: "captured", WindowID: windowID, ObservationID: response.ObservationID, Filename: filename + ".png", Coordinates: coordinates}, []tools.Block{block}
}

func directScreenshotInfo(ctx context.Context, store *objects.Store, callID, windowID string, response desktop.Response) (*screenshotInfo, []tools.Block) {
	if !response.OK {
		cause := response.Cause
		if cause == "" {
			cause = "screenshot_action_failed"
		}
		message := response.Message
		if message == "" {
			message = "The screenshot action did not complete."
		}
		return &screenshotInfo{Status: "failed", Cause: cause, Message: message, WindowID: preferredWindowID(response, windowID)}, nil
	}
	if len(response.Screenshot) == 0 {
		return &screenshotInfo{Status: "failed", Cause: "screenshot_missing_image", Message: "The screenshot action succeeded but returned no image.", WindowID: preferredWindowID(response, windowID)}, nil
	}
	filename := screenshotFilename(callID, nil)
	block, coordinates, cause := attachScreenshot(ctx, store, filename, response.Screenshot)
	if cause != "" {
		message := "The screenshot was captured but could not be attached to this result."
		if cause == "screenshot_png_invalid" {
			message = "The screenshot was captured but could not be prepared for display."
		}
		return &screenshotInfo{Status: "failed", Cause: cause, Message: message, WindowID: preferredWindowID(response, windowID)}, nil
	}
	return &screenshotInfo{Status: "captured", WindowID: preferredWindowID(response, windowID), ObservationID: response.ObservationID, Filename: filename + ".png", Coordinates: coordinates}, []tools.Block{block}
}

func responseWindowID(response desktop.Response) string {
	if response.Window == nil {
		return ""
	}
	return response.Window.ID
}

func preferredWindowID(response desktop.Response, requested string) string {
	if id := responseWindowID(response); id != "" {
		return id
	}
	return requested
}
