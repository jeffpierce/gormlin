package codex

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
)

func TestNormalizeTurnStartPreservesAcceptedNativeEffort(t *testing.T) {
	for _, effort := range []string{"low", "future-native-token"} {
		params := turnStartParams{ThreadID: "thread", Input: []appserver.UserInput{{Type: "text", Text: "hello"}},
			Model: "future-model", Effort: effort}
		wire, err := NormalizeTurnStartParams(params)
		if err != nil || wire.Effort == nil || *wire.Effort != effort {
			t.Fatalf("normalized effort %q = %#v, %v", effort, wire.Effort, err)
		}
	}
}

func TestNormalizeTurnStartOmitsProviderDefaultEffort(t *testing.T) {
	params := turnStartParams{ThreadID: "thread", Input: []appserver.UserInput{{Type: "text", Text: "hello"}}, Model: "model"}
	wire, err := NormalizeTurnStartParams(params)
	if err != nil || wire.Effort != nil {
		t.Fatalf("provider-default effort should be omitted: %#v, %v", wire.Effort, err)
	}
}
