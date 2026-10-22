//go:build windows && cgo

package capture

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"testing"
)

// These exercise the actual same-executable protocol boundary, without invoking
// native capture or launching a window. They also force the native C ABI to link.
func TestWorkerRejectsMalformedProtocolBeforeNativeCapture(t *testing.T) {
	cases := []string{
		`{}`, `null`, `{"version":1,"child_hwnd":1,"owner_pid":1,"extra":true}`,
		`{"version":1,"child_hwnd":1,"owner_pid":1,"owner_pid":2}`,
		`{"version":1,"child_hwnd":1,"owner_pid":1} {}`,
		`{"version":1,"child_hwnd":1.5,"owner_pid":1}`,
		strings.Repeat("x", maxRequestBytes+1),
	}
	for _, raw := range cases {
		var out bytes.Buffer
		handled, code := WorkerMain([]string{workerArg}, strings.NewReader(raw), &out, io.Discard)
		if !handled || code != 1 {
			t.Fatalf("malformed input not refused: %t %d", handled, code)
		}
		var reply response
		if err := json.Unmarshal(out.Bytes(), &reply); err != nil || reply.Error == nil || reply.Error.Code != "worker_protocol" || reply.Result != nil {
			t.Fatalf("invalid refusal: %q (%v)", out.String(), err)
		}
	}
}
func TestWorkerArgDoesNotConsumeOrdinaryStartup(t *testing.T) {
	handled, code := WorkerMain([]string{"--debug=browser"}, nil, io.Discard, io.Discard)
	if handled || code != 0 {
		t.Fatal("ordinary startup consumed")
	}
	handled, code = WorkerMain([]string{workerArg, "extra"}, nil, io.Discard, io.Discard)
	if !handled || code == 0 {
		t.Fatal("extra worker argv accepted")
	}
}
