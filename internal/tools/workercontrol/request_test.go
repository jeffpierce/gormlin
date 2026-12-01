package workercontrol

import (
	"strings"
	"testing"
)

func TestDecodeControlActionsIgnoreUnusedFields(t *testing.T) {
	for _, tc := range []struct {
		name, raw string
	}{
		{"stop", `{"action":"stop","operation_id":"op","text":"unused"}`},
		{"steer", `{"action":"steer","operation_id":"op","text":"fix it","mode":"graceful","limit":1}`},
		{"detach", `{"action":"detach","operation_id":"op","waiter_id":"waiter","text":"unused"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := decode([]byte(tc.raw)); err != nil {
				t.Fatalf("decode %s with unused fields: %v", tc.name, err)
			}
		})
	}
}

func TestDecodeStopRefusesJobAndWaiterSelectors(t *testing.T) {
	for _, field := range []string{"job_id", "waiter_id"} {
		if _, err := decode([]byte(`{"action":"stop","operation_id":"op","` + field + `":"selected"}`)); err == nil || !strings.Contains(err.Error(), "worker_control field is not valid for stop: "+field) {
			t.Fatalf("stop with %s must be refused as a broad target: %v", field, err)
		}
	}
}

func TestDecodeReadRefusesOperationSelector(t *testing.T) {
	if _, err := decode([]byte(`{"action":"read","command_id":"command","operation_id":"operation"}`)); err == nil || !strings.Contains(err.Error(), "worker_control field is not valid for read: operation_id") {
		t.Fatalf("read with operation_id must preserve the target selector refusal: %v", err)
	}
}

func TestDecodeRefusesModeAndVersionSelectorsOutsideTheirAction(t *testing.T) {
	for _, tc := range []struct{ action, field, want string }{
		{"stop", "mode", "worker_control field is not valid for stop: mode"},
		{"query", "version", "worker_control field is not valid for query: version"},
		{"stop", "attempt_id", "worker_control field is not valid for stop: attempt_id"},
	} {
		raw := `{"action":"` + tc.action + `","operation_id":"op","` + tc.field + `":"selected"}`
		if _, err := decode([]byte(raw)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s with %s must preserve its selector: %v", tc.action, tc.field, err)
		}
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
