package workercontrol

import (
	"strings"
	"testing"
)

func TestDecodeRejectsStringifiedTargetAndWaiterWithActionableError(t *testing.T) {
	for _, tc := range []struct {
		name, raw, field string
	}{
		{"target", `{"action":"stop","target":"{\"operation_id\":\"op\"}"}`, "target"},
		{"waiter", `{"action":"detach","target":{"operation_id":"op","usage_attempt_id":"usage","control_generation":1},"waiter":"{\"waiter_id\":\"waiter\"}"}`, "waiter"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := decode([]byte(tc.raw)); err == nil || !strings.Contains(err.Error(), "worker_control "+tc.field+" must be the raw object returned by query") {
				t.Fatalf("decode error = %v", err)
			}
		})
	}
}

func TestDecodeExplainsOperationIDIsNotAMutationField(t *testing.T) {
	raw := `{"action":"detach","operation_id":"do-not-echo","target":{"operation_id":"op","usage_attempt_id":"usage","control_generation":1},"waiter":{"waiter_id":"waiter"}}`
	_, err := decode([]byte(raw))
	if err == nil || !strings.Contains(err.Error(), "operation_id is only allowed for query/history") || strings.Contains(err.Error(), "do-not-echo") {
		t.Fatalf("decode error = %v", err)
	}
}
