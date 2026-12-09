//go:build windows || darwin || linux

package cef

import "testing"

func TestPageCanvasFailureCauseNames(t *testing.T) {
	tests := []struct {
		code int
		want string
	}{
		{1, "renderer_context_unavailable"},
		{2, "renderer_handler_allocation_failed"},
		{3, "renderer_report_function_create_failed"},
		{4, "renderer_script_too_long"},
		{5, "renderer_script_evaluation_failed"},
		{6, "renderer_runner_function_create_failed"},
		{7, "renderer_report_function_missing"},
		{8, "renderer_invalid_scheme"},
		{9, "renderer_probe_exception"},
		{10, "renderer_probe_execution_failed"},
		{11, "renderer_probe_request_limit"},
		{12, "renderer_bad_probe_request"},
		{99, "renderer_unknown_cause"},
	}
	for _, test := range tests {
		if got := pageCanvasRendererCause(test.code); got != test.want {
			t.Errorf("cause %d = %q, want %q", test.code, got, test.want)
		}
	}
}

func TestPageCanvasExceptionMessageIsBounded(t *testing.T) {
	input := make([]uint16, 200)
	for i := range input {
		input[i] = 'x'
	}
	if got := pageCanvasMessage(input); len([]rune(got)) != 128 {
		t.Fatalf("message has %d runes, want 128", len([]rune(got)))
	}
	if got := pageCanvasMessage([]uint16{'b', 'a', 'd', 0xD800}); got != "bad�" {
		t.Fatalf("invalid UTF-16 decoded as %q", got)
	}
}

func TestPageCanvasTimeoutIsWarnAndCloseIsDebug(t *testing.T) {
	tests := []struct {
		outcome int
		event   string
		level   int
	}{
		{5, "cef.page_canvas.probe_abandoned", -4},
		{7, "cef.page_canvas.probe_timeout", 4},
	}
	for _, test := range tests {
		event, level := pageCanvasOutcomeLog(test.outcome)
		if event != test.event || int(level) != test.level {
			t.Errorf("outcome %d = (%q, %d), want (%q, %d)",
				test.outcome, event, level, test.event, test.level)
		}
	}
}
