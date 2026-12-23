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
		Instructions: resolved,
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
	short.AgentDefinition = &seam.StandingAgentDefinition{Instructions: emptyResolved}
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

func TestGoalPromptEstimateCountsCurrentAndRetainedOnce(t *testing.T) {
	text := strings.Repeat("goal", 900)
	req := seam.DispatchRequest{Binding: seam.BindingCoordinate{ExecutionMode: seam.ExecutionModeOrdinary}, History: seam.Transcript{Entries: []seam.TranscriptEntry{{Input: seam.TextContent("one")}}}}
	base := Estimate(req)
	req.GoalInstructions = text
	req.HostPromptAppends = []seam.HostPromptAppend{{Text: text}}
	if got := Estimate(req) - base; got != EstimateBytes(len(text)) {
		t.Fatalf("current goal delta %d", got)
	}
	req.GoalInstructions = "" // no active goal; the old block still occupies history
	req.History.Entries[0].HostPromptAppends = req.HostPromptAppends
	req.HostPromptAppends = nil
	if got := Estimate(req) - base; got < EstimateBytes(len(text)) || got > EstimateBytes(len(text))+50 {
		t.Fatalf("retained goal delta %d", got)
	}
}
