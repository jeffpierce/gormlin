package workercontrol

import (
	"strings"
	"testing"
)

// The old shape (a target copied from query, a waiter object) is gone; the error says what to send instead.
func TestDecodeExplainsTargetAndWaiterAreGone(t *testing.T) {
	for _, tc := range []struct{ name, raw, field string }{
		{"target", `{"action":"stop","target":{"operation_id":"op","usage_attempt_id":"usage","control_generation":1}}`, "target"},
		{"waiter", `{"action":"detach","operation_id":"op","waiter":{"waiter_id":"waiter"}}`, "waiter"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := decode([]byte(tc.raw)); err == nil || !strings.Contains(err.Error(), "no longer takes "+tc.field) || !strings.Contains(err.Error(), "operation_id") {
				t.Fatalf("decode error = %v", err)
			}
		})
	}
}

// Stop needs only operation_id; detach adds job_id or waiter_id.
func TestDecodeStopAndDetachTakeOperationID(t *testing.T) {
	if p, err := decode([]byte(`{"action":"stop","operation_id":"op"}`)); err != nil || p.OperationID != "op" {
		t.Fatalf("stop by operation_id: %+v %v", p, err)
	}
	if p, err := decode([]byte(`{"action":"detach","operation_id":"op","job_id":"job"}`)); err != nil || p.JobID != "job" {
		t.Fatalf("detach by job_id: %+v %v", p, err)
	}
	if p, err := decode([]byte(`{"action":"detach","operation_id":"op","waiter_id":"waiter"}`)); err != nil || p.WaiterID != "waiter" {
		t.Fatalf("detach by waiter_id: %+v %v", p, err)
	}
	if _, err := decode([]byte(`{"action":"detach","operation_id":"op"}`)); err == nil || !strings.Contains(err.Error(), "job_id") {
		t.Fatalf("detach without job_id or waiter_id: %v", err)
	}
	if _, err := decode([]byte(`{"action":"stop"}`)); err == nil || !strings.Contains(err.Error(), "operation_id") {
		t.Fatalf("stop without operation_id: %v", err)
	}
	if _, err := decode([]byte(`{"action":"stop","operation_id":"op","job_id":"job"}`)); err == nil {
		t.Fatal("job_id must be refused for stop")
	}
}

// Each control gets its own identity.
func TestCommandIDIsFreshPerControl(t *testing.T) {
	if a, b := commandID(), commandID(); a == "" || a == b {
		t.Fatalf("command ids must differ: %q %q", a, b)
	}
}
