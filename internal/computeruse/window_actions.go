package computeruse

import (
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Window management: window_rect reads a window's show state and outer
// bounds; window_minimize/maximize/restore/move/resize change them. Every
// mutation reads the window back from the platform and reports requested vs
// actual. The platform layers refuse with a typed cause when the window cannot
// do it (window_not_minimizable, window_not_maximizable, window_not_resizable,
// window_minimized, window_maximized); this file decides the readback verdict.

const (
	maxWindowDimension = 32767
	minWindowCoord     = -32768
)

func isWindowManagement(action string) bool {
	switch action {
	case "window_minimize", "window_maximize", "window_restore", "window_move", "window_resize":
		return true
	}
	return false
}

// validateWindowGeometry fails a window_move/window_resize whose numbers cannot
// be a screen position or size, before any helper is started.
func validateWindowGeometry(req Request) error {
	switch req.Action {
	case "window_move":
		if req.X < minWindowCoord || req.X > maxWindowDimension || req.Y < minWindowCoord || req.Y > maxWindowDimension {
			return errors.New("window_position_out_of_range")
		}
	case "window_resize":
		if req.Width < 1 || req.Width > maxWindowDimension || req.Height < 1 || req.Height > maxWindowDimension {
			return errors.New("window_size_out_of_range")
		}
	}
	return nil
}

func windowRequested(req Request) *WindowRequest {
	switch req.Action {
	case "window_minimize":
		return &WindowRequest{State: "minimized"}
	case "window_maximize":
		return &WindowRequest{State: "maximized"}
	case "window_restore":
		return &WindowRequest{State: "normal"}
	case "window_move":
		return &WindowRequest{State: "normal", X: &req.X, Y: &req.Y}
	case "window_resize":
		return &WindowRequest{State: "normal", Width: &req.Width, Height: &req.Height}
	}
	return nil
}

// FinishWindowAction is the readback verdict shared by every platform backend.
// native is the platform's response: ok with the window as read back after the
// attempt, or a typed refusal (which is returned with the request attached).
func FinishWindowAction(req Request, native Response) Response {
	requested := windowRequested(req)
	native.Requested = requested
	if !native.OK {
		return native
	}
	if native.Window == nil || requested == nil {
		return Response{Cause: "window_readback_unavailable", Message: "the platform did not report the window after " + req.Action, EffectPossible: true, Requested: requested}
	}
	actual := native.Window
	if actual.State != requested.State {
		return windowVerdict("window_state_refused", requested, actual)
	}
	if requested.X != nil && (actual.Bounds.X != *requested.X || actual.Bounds.Y != *requested.Y) {
		return windowVerdict("window_geometry_refused", requested, actual)
	}
	if requested.Width != nil && (actual.Bounds.Width != *requested.Width || actual.Bounds.Height != *requested.Height) {
		return windowVerdict("window_geometry_refused", requested, actual)
	}
	return native
}

func windowVerdict(cause string, requested *WindowRequest, actual *Window) Response {
	return Response{Cause: cause, EffectPossible: true, Window: actual, Requested: requested,
		Message: fmt.Sprintf("the window did not end as requested: requested %s, actual %s", describeRequest(requested), describeWindow(actual))}
}

func describeRequest(r *WindowRequest) string {
	out := "state=" + r.State
	if r.X != nil {
		out += fmt.Sprintf(" position=(%d,%d)", *r.X, *r.Y)
	}
	if r.Width != nil {
		out += fmt.Sprintf(" size=%dx%d", *r.Width, *r.Height)
	}
	return out
}

func describeWindow(w *Window) string {
	return fmt.Sprintf("state=%s position=(%d,%d) size=%dx%d", w.State, w.Bounds.X, w.Bounds.Y, w.Bounds.Width, w.Bounds.Height)
}

// afterWindowManagement runs under s.mu after a window_* action. The window's
// geometry changed, so every earlier observation (whose bounds guard pointer
// input) is stale; a successful action registers the readback as the one fresh
// observation and hands its id back, so the model can continue without a
// separate screenshot. A failed one leaves no observation (the caller already
// dropped them when the effect was possible).
func (s *Service) afterWindowManagement(req Request, response *Response) {
	actual := ""
	if response.Window != nil {
		actual = describeWindow(response.Window)
	}
	requested := ""
	if response.Requested != nil {
		requested = describeRequest(response.Requested)
	}
	s.log.Info("computer use window action", "module", "computeruse", "receipt", true, "operation_id", s.state.Owner.OperationID,
		"action", req.Action, "window_id", req.WindowID, "ok", response.OK, "cause", response.Cause,
		"requested", requested, "actual", actual)
	if response.Window == nil {
		return
	}
	s.observations = map[string]Response{}
	s.windows[response.Window.ID] = *response.Window
	if !response.OK || s.state.Status != "active" {
		return
	}
	response.ObservationID = string(seam.NewOpaqueID())
	saved := *response
	s.observations[response.ObservationID] = saved
	s.state.Target = response.Window.Title
	s.state.WindowID = response.Window.ID
}
