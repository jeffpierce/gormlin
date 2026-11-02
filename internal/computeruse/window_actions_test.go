package computeruse

import "testing"

func win(state string, x, y, w, h int) *Window {
	return &Window{ID: "w", State: state, Bounds: Rect{X: x, Y: y, Width: w, Height: h}}
}

// Pins the readback verdict: a window that ends elsewhere than requested must
// fail with a typed cause and still carry the actual window.
func TestFinishWindowActionVerdict(t *testing.T) {
	cases := []struct {
		name   string
		req    Request
		native Response
		cause  string
	}{
		{"maximize ok", Request{Action: "window_maximize"}, Response{OK: true, Window: win("maximized", 0, 0, 1920, 1040)}, ""},
		{"maximize refused", Request{Action: "window_maximize"}, Response{OK: true, Window: win("normal", 10, 10, 800, 600)}, "window_state_refused"},
		{"move ok", Request{Action: "window_move", X: -1200, Y: 40}, Response{OK: true, Window: win("normal", -1200, 40, 800, 600)}, ""},
		{"move clamped", Request{Action: "window_move", X: 5000, Y: 40}, Response{OK: true, Window: win("normal", 1900, 40, 800, 600)}, "window_geometry_refused"},
		{"resize ok", Request{Action: "window_resize", Width: 640, Height: 480}, Response{OK: true, Window: win("normal", 0, 0, 640, 480)}, ""},
		{"resize clamped", Request{Action: "window_resize", Width: 100, Height: 100}, Response{OK: true, Window: win("normal", 0, 0, 200, 150)}, "window_geometry_refused"},
		{"restore left maximized", Request{Action: "window_restore"}, Response{OK: true, Window: win("maximized", 0, 0, 1920, 1040)}, "window_state_refused"},
		{"native typed refusal passes through", Request{Action: "window_resize", Width: 1, Height: 1}, Response{Cause: "window_not_resizable"}, "window_not_resizable"},
		{"missing readback", Request{Action: "window_minimize"}, Response{OK: true}, "window_readback_unavailable"},
	}
	for _, c := range cases {
		got := FinishWindowAction(c.req, c.native)
		if got.Cause != c.cause || got.OK != (c.cause == "") {
			t.Errorf("%s: cause=%q ok=%v, want cause %q", c.name, got.Cause, got.OK, c.cause)
		}
		if got.Requested == nil {
			t.Errorf("%s: requested not echoed", c.name)
		}
		if c.cause == "window_state_refused" || c.cause == "window_geometry_refused" {
			if got.Window == nil || got.Message == "" {
				t.Errorf("%s: refusal must carry actual window and message", c.name)
			}
		}
	}
}

func TestValidateWindowRequests(t *testing.T) {
	if err := ValidateRequest(Request{Action: "window_move", X: -1500, Y: -20}); err != nil {
		t.Errorf("negative move rejected: %v", err)
	}
	if err := ValidateRequest(Request{Action: "window_move", X: 40000}); err == nil {
		t.Error("out-of-range move accepted")
	}
	if err := ValidateRequest(Request{Action: "window_resize", Width: 0, Height: 10}); err == nil {
		t.Error("zero-width resize accepted")
	}
	if err := ValidateRequest(Request{Action: "window_rect", WindowID: "x"}); err != nil {
		t.Errorf("window_rect rejected: %v", err)
	}
	if err := ValidateRequest(Request{Action: "click", X: -1}); err == nil {
		t.Error("negative pointer coordinate accepted")
	}
}
