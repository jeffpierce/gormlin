package usage

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestObservationKeyIgnoresStandingInstructionsKeepsTurnIdentity(t *testing.T) {
	first := int64(7)
	base := seam.UsageObservation{
		Source:    "turn/tokenUsage",
		SourceKey: "usage",
		Scope:     "thread_cumulative",
		Counters:  seam.UsageCounters{TotalTokens: &first},
		ProviderSession: &seam.ProviderSession{
			ProviderSessionID: "thread-1",
			ProviderTurnID:    "turn-1",
			StandingInstructions: &seam.NativeStandingInstructionState{
				Format: "standing-a",
			},
		},
	}
	second := base
	second.ProviderSession = &seam.ProviderSession{
		ProviderSessionID: "thread-1",
		ProviderTurnID:    "turn-1",
		StandingInstructions: &seam.NativeStandingInstructionState{
			Format: "standing-b",
		},
	}
	firstKey, err := observationKey(base)
	if err != nil {
		t.Fatal(err)
	}
	secondKey, err := observationKey(second)
	if err != nil {
		t.Fatal(err)
	}
	if firstKey != secondKey {
		t.Fatalf("standing-instruction metadata changed usage key: %q != %q", firstKey, secondKey)
	}
	second.ProviderSession.ProviderTurnID = "turn-2"
	thirdKey, err := observationKey(second)
	if err != nil {
		t.Fatal(err)
	}
	if firstKey == thirdKey {
		t.Fatal("turn identity did not change usage key")
	}
}
