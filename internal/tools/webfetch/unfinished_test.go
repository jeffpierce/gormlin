package webfetch

import (
	"context"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/readsnap"
	"github.com/jeffpierce/gormlin/internal/tools"
)

const unfinishedWords = "had not finished loading"

// gormlin_bugs:667: a page read before its load event reached the model as a
// plain success with http_status=0.
func TestFetchSaysThePageHadNotFinishedLoading(t *testing.T) {
	shortLoadWait(t)
	for name, tc := range map[string]struct {
		browserStatus int
		want          string
	}{
		"status not known":            {0, "http_status=unknown "},
		"status known to the browser": {403, "http_status=403 "},
	} {
		t.Run(name, func(t *testing.T) {
			s := &fakeSession{events: make(chan Event), page: Page{URL: "https://news.example/story", Text: strings.Repeat("word ", 500),
				DocumentReadyState: "interactive", HTTPStatus: tc.browserStatus}}
			h := handler(fakeOpener{s}, newGate(), nil, readsnap.New(readsnap.Options{}))
			first, err := h(context.Background(), tools.ToolCall{ID: "t1", Arguments: []byte(`{"url":"https://news.example/story","limit":1000}`)})
			if err != nil || first.IsError {
				t.Fatalf("err=%v result=%+v", err, first)
			}
			if !strings.Contains(first.Content, tc.want) {
				t.Errorf("result does not say %q:\n%.400s", tc.want, first.Content)
			}
			cursor := regexp.MustCompile(`next_cursor: (\S+)`).FindStringSubmatch(first.Content)
			if cursor == nil {
				t.Fatalf("no second page: %.400s", first.Content)
			}
			second, err := h(context.Background(), tools.ToolCall{ID: "t2", Arguments: []byte(`{"cursor":"` + cursor[1] + `"}`)})
			if err != nil || second.IsError {
				t.Fatalf("err=%v result=%+v", err, second)
			}
			for page, result := range []tools.ToolResult{first, second} {
				facts, _, _ := strings.Cut(result.Content, "BEGIN UNTRUSTED CONTENT")
				if strings.Count(facts, unfinishedWords) != 1 {
					t.Errorf("page %d does not say once that loading had not finished:\n%s", page+1, facts)
				}
			}
		})
	}
}

// A load event that arrives while the page settles still counts: the text is
// read after it, so there is nothing to warn about.
func TestFetchDoesNotWarnAboutAPageThatFinishedLoading(t *testing.T) {
	shortLoadWait(t)
	for name, late := range map[string]bool{"before the read": false, "while it settled": true} {
		t.Run(name, func(t *testing.T) {
			s := &fakeSession{events: make(chan Event, 1), page: Page{URL: "https://news.example/story", Text: "word", DocumentReadyState: "complete"}}
			loaded := Event{Kind: EventLoadEnd, Aux: 200}
			if late { // after the wait for the load gave up, inside the settle that follows
				time.AfterFunc(settleAfterLoad/2, func() { s.events <- loaded })
			} else {
				s.events <- loaded
			}
			out, f := run(context.Background(), s, "", "fetch-test", s.page.URL)
			if f != nil {
				t.Fatal(f)
			}
			if out.interactive != late || out.loads != 1 {
				t.Fatalf("interactive=%v loads=%d; the test did not reach its case", out.interactive, out.loads)
			}
			result, err := succeed(context.Background(), readsnap.New(readsnap.Options{}), "fetch-test", "news.example", "", request{}, out, time.Now())
			if err != nil || strings.Contains(result.Content, unfinishedWords) || !strings.Contains(result.Content, "http_status=200 ") {
				t.Fatalf("err=%v result=%s", err, result.Content)
			}
		})
	}
}
