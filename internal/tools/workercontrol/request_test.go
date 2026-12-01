package workercontrol

import (
	"strings"
	"testing"
)

func TestDecodeControlActionsIgnoreUnusedFields(t *testing.T) {
	for _, tc := range []struct {
		name, raw string
	}{
		{"stop", `{"action":"stop","operation_id":"op","text":"unused","job_id":"job"}`},
		{"steer", `{"action":"steer","operation_id":"op","text":"fix it","job_id":"unused","waiter_id":"unused"}`},
		{"detach", `{"action":"detach","operation_id":"op","waiter_id":"waiter","text":"unused","mode":"unused"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := decode([]byte(tc.raw)); err != nil {
				t.Fatalf("decode %s with unused fields: %v", tc.name, err)
			}
		})
	}
}

func TestDecodeStopAndDetachKeepRequiredFields(t *testing.T) {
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
	if _, err := decode([]byte(`{"action":"steer","operation_id":"op","text":"correct","mode":"violent"}`)); err == nil || !strings.Contains(err.Error(), "mode") {
		t.Fatalf("steer with invalid used mode: %v", err)
	}
}

func TestCommandIDIsFreshPerControl(t *testing.T) {
	if a, b := commandID(), commandID(); a == "" || a == b {
		t.Fatalf("command ids must differ: %q %q", a, b)
	}
}
