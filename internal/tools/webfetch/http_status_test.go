package webfetch

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/dom"
	"github.com/jeffpierce/gormlin/internal/browser/readsnap"
)

// navigatingSession reports its events when the fetch has come that far.
type navigatingSession struct {
	fakeSession
	duringRead, duringExtract []Event
}

// lostCommit is a commit the browser made whose event never arrives.
var lostCommit = Event{Kind: -1}

func (s *navigatingSession) report(events []Event) {
	for _, ev := range events {
		if ev.Kind == EventSiteRefused {
			s.refusal = ev // raised, and not on Events yet
			continue
		}
		if ev.Kind == EventCommit || ev == lostCommit {
			s.commits++
		}
		if ev != lostCommit {
			s.events <- ev
		}
	}
}

func (s *navigatingSession) Read(ctx context.Context) (Page, error) {
	s.report(s.duringRead)
	s.duringRead = nil
	return s.fakeSession.Read(ctx)
}

func (s *navigatingSession) Extract(ctx context.Context, selector string) (dom.Extraction, error) {
	s.report(s.duringExtract)
	return s.fakeSession.Extract(ctx, selector)
}

// The status and the unfinished note are those of the document whose text is
// returned, never of one that was there before it.
func TestFetchStatusAndNoteAreOfTheDocumentWhoseTextIsReturned(t *testing.T) {
	commit := Event{Kind: EventCommit}
	load := func(status int) Event { return Event{Kind: EventLoadEnd, Aux: status} }
	first := []Event{commit, load(403)}
	const replaced = "unknown_document_replaced_while_read"
	for name, tc := range map[string]struct {
		before, duringRead, duringExtract []Event
		status, source                    string
		unfinished                        bool
	}{
		"one document":                              {first, nil, nil, "403", "load_event", false},
		"committed while it settled":                {append(first, commit), nil, nil, "unknown", "unknown_no_load_event", true},
		"committed just before the text is read":    {first, []Event{commit}, nil, "unknown", "unknown_no_load_event", true},
		"both loaded":                               {append(first, commit, load(200)), nil, nil, "200", "load_event", false},
		"both loaded just before the text is read":  {first, []Event{commit, load(200)}, nil, "200", "load_event", false},
		"committed during the extraction":           {first, nil, []Event{commit}, "unknown", replaced, true},
		"committed and loaded during it":            {first, nil, []Event{commit, load(200)}, "unknown", replaced, true},
		"a commit during it whose event is missing": {first, nil, []Event{lostCommit}, "unknown", replaced, true},
		"a commit whose event is missing":           {first, []Event{lostCommit}, nil, "unknown", "unknown_commit_event_missing", true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := &navigatingSession{duringRead: tc.duringRead, duringExtract: tc.duringExtract, fakeSession: fakeSession{events: make(chan Event, 8),
				page: Page{URL: "https://news.example/story", Text: "word", DocumentReadyState: "complete"}}}
			s.report(tc.before)
			out, f := run(context.Background(), s, "", "fetch-test", s.page.URL)
			if f != nil {
				t.Fatal(f)
			}
			result, err := succeed(context.Background(), readsnap.New(readsnap.Options{}), "fetch-test", "news.example", "", request{}, out, time.Now())
			if err != nil || !strings.Contains(result.Content, "http_status="+tc.status+" ") || out.statusSource != tc.source ||
				strings.Contains(result.Content, unfinishedWords) != tc.unfinished {
				t.Fatalf("err=%v source=%s, want status %s from %s, unfinished %v:\n%s", err, out.statusSource, tc.status, tc.source, tc.unfinished, result.Content)
			}
		})
	}
}

// A site rule that stops the page while its text is read ends the fetch, as it
// does before; a download the loaded page starts then does not.
func TestFetchSiteRefusalWhileTheTextIsReadEndsTheFetch(t *testing.T) {
	refused := []Event{{Kind: EventSiteRefused, Aux: 1, Text: "You got your first site rule"}}
	for name, tc := range map[string]struct {
		duringRead, duringExtract []Event
		code                      string
	}{
		"during the probe":                 {refused, nil, codeEgressRefused},
		"during the extraction":            {nil, refused, codeEgressRefused},
		"a download during the extraction": {nil, []Event{{Kind: EventDownload}}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := &navigatingSession{duringRead: tc.duringRead, duringExtract: tc.duringExtract, fakeSession: fakeSession{events: make(chan Event, 8),
				page: Page{URL: "https://news.example/story", Text: "word", DocumentReadyState: "complete"}}}
			s.report([]Event{{Kind: EventCommit}, {Kind: EventLoadEnd, Aux: 200}})
			code := ""
			if _, f := run(context.Background(), s, "", "fetch-test", s.page.URL); f != nil {
				code = f.code
			}
			if code != tc.code {
				t.Fatalf("code %q, want %q", code, tc.code)
			}
		})
	}
}

// A load event during the extraction brings the status of the document, but
// its text may have been read before the event.
func TestFetchLoadEventDuringTheExtractionKeepsTheNote(t *testing.T) {
	shortLoadWait(t)
	s := &navigatingSession{duringExtract: []Event{{Kind: EventLoadEnd, Aux: 200}}, fakeSession: fakeSession{events: make(chan Event, 8),
		page: Page{URL: "https://news.example/story", Text: "word", DocumentReadyState: "interactive"}}}
	s.report([]Event{{Kind: EventCommit}})
	out, f := run(context.Background(), s, "", "fetch-test", s.page.URL)
	if f != nil || out.httpStatus != 200 || !out.unfinished {
		t.Fatalf("failure=%v status=%d unfinished=%v, want 200 and unfinished", f, out.httpStatus, out.unfinished)
	}
}
