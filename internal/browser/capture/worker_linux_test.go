//go:build linux

package capture

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// These fixtures reject requests before any X connection or capture is made.
func TestLinuxWorkerProtocolRejectsUnsafeRequests(t *testing.T) {
	for _, raw := range []string{
		`{}`, `{"version":1,"child_hwnd":1,"owner_pid":0}`,
		`{"version":1,"child_hwnd":4294967296,"owner_pid":1}`,
		`{"version":1,"child_hwnd":1,"owner_pid":1,"owner_pid":2}`,
		`{"version":1,"child_hwnd":1,"owner_pid":1,"unknown":true}`,
		strings.Repeat("x", maxRequestBytes+1),
	} {
		var out bytes.Buffer
		handled, code := WorkerMain([]string{workerArg}, strings.NewReader(raw), &out, &bytes.Buffer{})
		var reply response
		if !handled || code != 1 || json.Unmarshal(out.Bytes(), &reply) != nil || reply.Error == nil || reply.Result != nil {
			t.Fatalf("unsafe request not rejected: handled=%v code=%d reply=%s", handled, code, out.String())
		}
	}
}

func TestLinuxCaptureRefusesInvalidAndCancelled(t *testing.T) {
	if _, err := Capture(context.Background(), 0, uint32(os.Getpid())); err == nil {
		t.Fatal("accepted empty target")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Capture(ctx, 1, uint32(os.Getpid())); err == nil {
		t.Fatal("accepted cancelled capture")
	}
}
