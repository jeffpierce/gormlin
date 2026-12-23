package ollama

import (
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/provider/switchtest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestChatFromAnotherProviderContinuesOnOllama(t *testing.T) {
	binding := seam.BindingCoordinate{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route",
		RouteTypeID: localRoute, VendorModelID: "qwen3:4b", ExecutionMode: seam.ExecutionModeOrdinary}
	for _, sources := range [][]string{{"gemini"}, {"openai"}, {"anthropic"}, switchtest.Sources} {
		t.Run(strings.Join(sources, "+"), func(t *testing.T) {
			body, err := (&Adapter{binding: binding}).encode(switchtest.Request(binding, sources...))
			if err != nil {
				t.Fatalf("refused: %v", err)
			}
			switchtest.CheckForeign(t, string(body), sources...)
			if sources[0] == "gemini" && !strings.Contains(string(body), switchtest.ImageData) {
				t.Errorf("the Gemini image is missing: %s", body)
			}
		})
	}
}
