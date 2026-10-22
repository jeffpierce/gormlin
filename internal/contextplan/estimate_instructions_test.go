package contextplan

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestEstimateCountsResolvedInstructionsThroughProviderWrapper(t *testing.T) {
	resolved := strings.Repeat("elected instruction ", 80)
	req := seam.DispatchRequest{AgentDefinition: &seam.StandingAgentDefinition{
		Instructions:         "stale inline text",
		ResolvedInstructions: &resolved,
	}}
	before := req

	raw, err := json.Marshal(req.AgentDefinition)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), resolved) {
		t.Fatal("test setup: resolved Palace text unexpectedly serialized")
	}

	got := Estimate(req)
	emptyResolved := ""
	short := req
	short.AgentDefinition = &seam.StandingAgentDefinition{ResolvedInstructions: &emptyResolved}
	base := Estimate(short)
	wrappedLong := provider.ComposeStandingAgentInstructions(resolved)
	wrappedEmpty := provider.ComposeStandingAgentInstructions("")
	expectedDelta := int64(len(wrappedLong)-len(wrappedEmpty)) / 3
	if got-base < expectedDelta-1 || got-base > expectedDelta+1 {
		t.Fatalf("estimate delta=%d; canonical wrapped instruction bytes imply about %d tokens", got-base, expectedDelta)
	}
	if !reflect.DeepEqual(req, before) {
		t.Fatal("Estimate mutated the accepted provider request")
	}
}
