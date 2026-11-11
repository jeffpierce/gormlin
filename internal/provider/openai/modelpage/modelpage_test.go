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

// The "Model details" list as OpenAI published it for gpt-6.1-sol on 2026-11-10.
const solDetails = `# GPT-6.1 Sol

Model ID: ` + "`gpt-6.1-sol`" + `

## Model details

- Default snapshot: ` + "`gpt-6.1-sol`" + `
- Input modalities: text, image
- Output modalities: text
- Unsupported modalities: audio, video
- 1,050,000 context window
`

func TestParseReadsInputModalities(t *testing.T) {
	facts, err := Parse([]byte(solDetails))
	if err != nil || !reflect.DeepEqual(facts.InputModalities, []string{"text", "image"}) {
		t.Fatalf("facts = %+v, err = %v", facts, err)
	}
	if _, err := Parse([]byte("# A page\n\nNo details here.\n")); err == nil {
		t.Fatal("a page with no input modalities parsed")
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
