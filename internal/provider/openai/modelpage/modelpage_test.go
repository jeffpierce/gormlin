package modelpage

import (
	"context"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
)

// The facts of the gpt-6.1-sol page as OpenAI published it on 2026-11-10; the
// effort sentence wraps before its last level, as it does on that page.
const solDetails = `# GPT-6.1 Sol

Model ID: ` + "`gpt-6.1-sol`" + `

` + "`reasoning.effort` supports `low`, `medium` (default), `high`, `xhigh`, and\n`max`." + `

## Model details

- Default snapshot: ` + "`gpt-6.1-sol`" + `
- Input modalities: text, image
- Output modalities: text
- Unsupported modalities: audio, video
- 1,050,000 context window
- Maximum input tokens: 922,000
- 128,000 max output tokens

- API prompts with more than 272K input tokens are priced at 2x input and cache rates and 1.5x output for the full request.
`

func TestParseReadsWhatThePageStates(t *testing.T) {
	facts, err := Parse([]byte(solDetails))
	if err != nil {
		t.Fatal(err)
	}
	limit, derived := facts.InputLimit()
	want := Facts{InputModalities: []string{"text", "image"}, EffortLevels: []string{"low", "medium", "high", "xhigh", "max"},
		EffortDefault: "medium", ContextWindow: 1_050_000, MaxInputTokens: 922_000, MaxOutputTokens: 128_000, LongContextTier: 272_000}
	if !reflect.DeepEqual(facts, want) || limit != 922_000 || derived {
		t.Fatalf("facts = %+v, input limit %d derived %v", facts, limit, derived)
	}
	// The older phrasing, and a page that states only a window and a maximum output.
	older, err := Parse([]byte("Reasoning.effort supports: none (default), low, medium, high and xhigh.\n\n- 400,000 context window\n- 128,000 max output tokens\n"))
	limit, derived = older.InputLimit()
	if err != nil || !reflect.DeepEqual(older.EffortLevels, []string{"none", "low", "medium", "high", "xhigh"}) ||
		older.EffortDefault != "none" || limit != 272_000 || !derived || older.LongContextTier != 0 {
		t.Fatalf("older page facts = %+v, input limit %d derived %v, err %v", older, limit, derived, err)
	}
	// A sentence this reader does not understand yields no levels, never half a list.
	if odd, _ := Parse([]byte("reasoning.effort supports low, medium or sometimes high.\n- Input modalities: text\n")); odd.EffortLevels != nil {
		t.Fatalf("an unreadable effort sentence gave levels %v", odd.EffortLevels)
	}
	if _, err := Parse([]byte("# A page\n\nNo details here.\n")); err == nil {
		t.Fatal("a page with no model details parsed")
	}
}

func TestParseFixedReasoningEffort(t *testing.T) {
	const page = "For a fixed [reasoning effort](/api/docs/guides/reasoning#reasoning-effort), choose `low`, `medium`, `high`, `xhigh`, or `max`. Omit reasoning effort when you use persistent reasoning."
	facts, err := Parse([]byte(page))
	want := []string{"low", "medium", "high", "xhigh", "max"}
	if err != nil || !reflect.DeepEqual(facts.EffortLevels, want) || facts.EffortDefault != "" {
		t.Errorf("levels = %v, default = %q, err = %v", facts.EffortLevels, facts.EffortDefault, err)
	}
	malformed := strings.Replace(page, "or `max`", "or sometimes `max`", 1)
	if levels, def := parseEffort(malformed); levels != nil || def != "" {
		t.Errorf("malformed list gave levels %v, default %q", levels, def)
	}
}

func TestPageIDCoversSnapshotsAndFineTunes(t *testing.T) {
	for id, want := range map[string]string{
		"gpt-6.1-sol":                      "gpt-6.1-sol",
		"gpt-6.1-sol-2026-10-28":           "gpt-6.1-sol",
		"ft:gpt-6-luna-2026-08-01:acme::x": "gpt-6-luna",
		"../../etc/passwd":                 "",
		"":                                 "",
	} {
		if got := PageID(id); got != want {
			t.Errorf("PageID(%q) = %q, want %q", id, got, want)
		}
	}
}

// countingPages serves model pages by name and counts the fetches of each.
type countingPages struct {
	mu      sync.Mutex
	bodies  map[string]string
	fetched map[string]int
}

func (p *countingPages) RoundTrip(req *http.Request) (*http.Response, error) {
	name := strings.TrimSuffix(strings.TrimPrefix(req.URL.String(), pageBase), ".md")
	p.mu.Lock()
	if p.fetched == nil {
		p.fetched = map[string]int{}
	}
	p.fetched[name]++
	p.mu.Unlock()
	body, ok := p.bodies[name]
	status := http.StatusOK
	if !ok {
		status = http.StatusNotFound
	}
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}, Request: req}, nil
}

func (p *countingPages) count(name string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.fetched[name]
}

// One page serves a model and its dated snapshot; a model with no page keeps a cause.
func TestReadFetchesEachPageOnceAndNamesWhatItCouldNotRead(t *testing.T) {
	transport := &countingPages{bodies: map[string]string{"gpt-6.1-sol": solDetails}}
	facts, causes := Read(context.Background(), &http.Client{Transport: transport},
		[]string{"gpt-6.1-sol", "gpt-6.1-sol-2026-10-28", "text-embedding-9"})
	for _, id := range []string{"gpt-6.1-sol", "gpt-6.1-sol-2026-10-28"} {
		if !reflect.DeepEqual(facts[id].InputModalities, []string{"text", "image"}) {
			t.Fatalf("%s facts = %+v", id, facts[id])
		}
	}
	if transport.count("gpt-6.1-sol") != 1 {
		t.Fatalf("the shared page was fetched %d times", transport.count("gpt-6.1-sol"))
	}
	if causes["text-embedding-9"] != "page answered HTTP 404" || len(causes) != 1 {
		t.Fatalf("causes = %v", causes)
	}
}
