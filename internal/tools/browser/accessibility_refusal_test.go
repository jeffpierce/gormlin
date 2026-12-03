package browser

import (
	"errors"
	"strings"
	"testing"
)

type nativeRefusal struct{ code, cause string }

func (e nativeRefusal) Error() string         { return "cef read: " + e.code }
func (e nativeRefusal) ReadErrorCode() string { return e.code }
func (e nativeRefusal) ReadCause() string     { return e.cause }

// gormlin_bugs:584: a refused native tree read is ERR-BROWSER-AX-UNAVAILABLE
// with its real cause and a next step that can work: ERROR when the bridge
// broke, WARN when the tab changed under the read. Never a cursor hint.
func TestAccessibilityNativeRefusalIsTyped(t *testing.T) {
	cases := []struct{ name, code, cause, level, msg string }{
		{"bridge", "unavailable", "devtools_submission_refused: cef_browser_host_t.send_dev_tools_message returned 0",
			"ERROR", "browser read failed: native accessibility tree bridge"},
		{"tab_changed", "agent_detached", "", "WARN", "browser read refused: the tab changed under the accessibility tree read"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			count := captureLogs(t)
			f := &Family{DOM: fixedSnapshotDOM{axErr: &ReadStageError{Stage: "computed_tree", Err: nativeRefusal{c.code, c.cause}}}}
			_, err := readPageCall(t, f, map[string]any{"action": "read_accessibility_tree"})
			var typed *Error
			if !errors.As(err, &typed) || typed.Code != CodeAXUnavailable {
				t.Fatalf("refusal is not %s: %v", CodeAXUnavailable, err)
			}
			for _, want := range []string{"read_error_code=" + c.code, "stage=computed_tree", c.cause, "read_page"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("refusal %q lacks %q", err.Error(), want)
				}
			}
			if strings.Contains(err.Error(), "without a cursor") {
				t.Errorf("fresh read refusal carries a cursor hint: %q", err.Error())
			}
			errorLines := count("ERROR", "")
			if n := count(c.level, c.msg); n != 1 || (c.level == "WARN" && errorLines != 0) || (c.level == "ERROR" && errorLines != 1) {
				t.Fatalf("logged %s %q=%d, ERROR total=%d", c.level, c.msg, n, errorLines)
			}
		})
	}
}
