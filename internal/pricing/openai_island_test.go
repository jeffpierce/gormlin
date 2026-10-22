package pricing

import (
	"context"
	"testing"
)

// The published OpenAI page ships text-token rates only as an astro-island
// (no static <table>); that must count as a recognized anchor.
const openAIIslandOnlyPage = `<html><body><astro-island component-export="TextTokenPricingTables" props="{&quot;tier&quot;:[0,&quot;standard&quot;],&quot;rows&quot;:[1,[[1,[[0,&quot;gpt-6-luna&quot;],[0,0.1],[0,0.01],[0,0.125],[0,0.5]]]]]}"></astro-island></body></html>`

func TestOpenAIIslandOnlyPageParses(t *testing.T) {
	page, err := parseSource(context.Background(), "openai", []byte(openAIIslandOnlyPage), nil, nil)
	if err != nil || len(page.rates) != 4 {
		t.Fatalf("err=%v rates=%d", err, len(page.rates))
	}
	if len(scanAnchors("openai", []byte("<html><body><p>redesigned</p></body></html>"))) == 0 {
		t.Fatal("expected anchor report")
	}
}
