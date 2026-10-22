package anthropic

import (
	"encoding/json"
	"testing"
	"time"
)

func TestAnthropicSSEUsageRetainsAssignedTier(t *testing.T) {
	state := &streamState{usageFacts: make(map[string]json.RawMessage)}
	if err := state.mergeUsage(json.RawMessage(`{"service_tier":null}`)); err != nil {
		t.Fatal(err)
	}
	if err := state.mergeUsage(json.RawMessage(`{"service_tier":"priority","input_tokens":1,"cache_read_input_tokens":0,"cache_creation_input_tokens":0}`)); err != nil {
		t.Fatal(err)
	}
	usage := state.usage()
	if usage == nil || usage.ObservedServiceTier != "priority" {
		t.Fatalf("usage tier = %#v", usage)
	}
	observation := usageObservation(usage, nil, "req-1", "complete", time.Now())
	if observation.ObservedServiceTier != "priority" || observation.Counters.InputTokens == nil || *observation.Counters.InputTokens != 1 {
		t.Fatalf("observation lost response tier or usage counters: %+v", observation)
	}
}
