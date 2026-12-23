package gemini

import (
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/provider/switchtest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestChatFromAnotherProviderContinuesOnGemini(t *testing.T) {
	other := switchtest.Binding("gemini")
	other.AccountID, other.VendorModelID = "another-account", "gemini-3.8-pro"
	for name, test := range map[string]struct {
		binding seam.BindingCoordinate
		sources []string
	}{
		"openai":               {switchtest.Binding("gemini"), []string{"openai"}},
		"anthropic":            {switchtest.Binding("gemini"), []string{"anthropic"}},
		"both":                 {switchtest.Binding("gemini"), []string{"openai", "anthropic"}},
		"another Gemini model": {other, switchtest.Sources},
	} {
		t.Run(name, func(t *testing.T) {
			body, err := encodeRequest(switchtest.Request(test.binding, test.sources...), nil)
			if err != nil {
				t.Fatalf("refused: %v", err)
			}
			switchtest.CheckForeign(t, string(body), test.sources...)
			if strings.Contains(string(body), `"text":""`) {
				t.Errorf("an empty signature carrier was sent: %s", body)
			}
		})
	}
}

func TestOwnSignaturesAreKeptInAMixedChat(t *testing.T) {
	body, err := encodeRequest(switchtest.Request(switchtest.Binding("gemini"), "gemini", "openai", "anthropic"), nil)
	if err != nil {
		t.Fatal(err)
	}
	switchtest.CheckForeign(t, string(body), "openai", "anthropic")
	if got := strings.Count(string(body), switchtest.Signature("gemini")); got != 6 {
		t.Fatalf("%d of 6 own signatures replayed: %s", got, body)
	}
}
