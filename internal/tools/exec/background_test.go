package exec

import (
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func TestBackgroundAdmissionExposesOnlyJobLookupReceipt(t *testing.T) {
	admission := seam.JobAdmission{Job: seam.JobRecord{
		JobTarget: seam.JobTarget{JobID: "job-1", JobAttemptID: "attempt-1"},
		JobStartIntent: seam.JobStartIntent{Producer: seam.JobProducer{PrincipalID: "secret-principal"},
			Command: seam.JobCommand{Command: "sensitive argument"}},
		ReceiptID: "receipt-1", State: seam.JobAccepted,
	}, Replayed: true}
	result, err := tools.JSONResult(compactBackground(admission))
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]any
	if err := json.Unmarshal([]byte(result.Content), &wire); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"job", "producer", "binding", "command", "admission", "parts"} {
		if _, found := wire[key]; found {
			t.Errorf("background admission repeated internal field %q", key)
		}
	}
	for key, want := range map[string]any{"job_id": "job-1", "job_attempt_id": "attempt-1",
		"receipt_id": "receipt-1", "job_state": "accepted", "replayed": true} {
		if wire[key] != want {
			t.Errorf("%s = %v, want %v", key, wire[key], want)
		}
	}
}

func TestForegroundResultIsError(t *testing.T) {
	tests := []struct {
		name   string
		result Result
		want   bool
	}{
		{name: "success", result: Result{ExitCode: 0}, want: false},
		{name: "cancelled", result: Result{ExitCode: 1, ErrorCode: codeToolCancelled}, want: true},
		{name: "timeout", result: Result{ExitCode: 1, ErrorCode: codeToolTimeout}, want: true},
		{name: "nonzero exit", result: Result{ExitCode: 7, Error: "process exited"}, want: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := foregroundResultIsError(test.result); got != test.want {
				t.Fatalf("foregroundResultIsError(%+v) = %v, want %v", test.result, got, test.want)
			}
		})
	}
}
