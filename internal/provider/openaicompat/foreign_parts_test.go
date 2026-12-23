package openaicompat

import (
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/provider/openai"
	"github.com/jeffpierce/gormlin/internal/provider/switchtest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestChatFromAnotherProviderContinuesOnAnOpenAIFormatHost(t *testing.T) {
	binding := seam.BindingCoordinate{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route",
		RouteTypeID: "RT-OPENAI-COMPAT", VendorModelID: "host-model", ExecutionMode: seam.ExecutionModeOrdinary}
	for _, sources := range [][]string{{"gemini"}, {"openai"}, {"anthropic"}, switchtest.Sources} {
		t.Run(strings.Join(sources, "+"), func(t *testing.T) {
			body, err := openai.EncodeChatRequest(switchtest.Request(binding, sources...), nil, openai.ChatRequestOptions{Compat: true})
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
