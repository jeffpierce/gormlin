//go:build linux

package computeruse

// NativeAvailable is true on Linux: the backend is pure Go over X11 and D-Bus.
// Whether this particular session can be served (X11 present, not Wayland) is
// decided per start by platformSessionError, with a typed cause.
func NativeAvailable() bool { return true }

// ExecuteNative runs one request in the short-lived helper process. The helper
// inherits the host's environment (DISPLAY, DBUS_SESSION_BUS_ADDRESS): it is
// started by the host launcher without confinement (worker_backend.go), not
// inside the agent command sandbox that hides the session bus.
func ExecuteNative(req Request) Response {
	if f := checkLinuxSession(); f != nil {
		return f.response()
	}
	var response Response
	switch req.Action {
	case "windows":
		response = linuxListWindows()
	case "inspect":
		response = linuxInspect(req)
	case "inspect_stable":
		req.Action = "inspect"
		response = inspectStable(req, linuxInspect)
	case "screenshot":
		response = linuxScreenshot(req.WindowID)
	case "window_rect":
		response = linuxValidate(req.WindowID)
	case "window_minimize", "window_maximize", "window_restore", "window_move", "window_resize":
		return FinishWindowAction(req, linuxWindowAction(req))
	case "invoke", "set_value", "toggle", "select", "expand", "collapse", "scroll_into_view", "focus":
		response = linuxSemantic(req)
	case "scroll":
		if req.ElementID != "" {
			response = linuxSemantic(req)
		} else {
			response = linuxInput(req)
		}
	case "activate", "move", "click", "double_click", "right_click", "drag", "type_text", "key", "release_input":
		response = linuxInput(req)
	case "launch":
		return Response{Cause: "launch_not_supported"}
	default:
		return Response{Cause: "unsupported_action"}
	}
	return response
}
