package webfetch

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/browser/dom"
)

// navigatingSession answers each Read with the next page and stays on the last
// one, which is also the one extracted.
type navigatingSession struct {
	fakeSession
	pages []Page
	reads int
}

func (s *navigatingSession) Read(context.Context) (Page, error) {
	page := s.pages[min(s.reads, len(s.pages)-1)]
	s.reads++
	return page, nil
}

func (s *navigatingSession) Extract(context.Context, string) (dom.Extraction, error) {
	page := s.pages[min(s.reads, len(s.pages)-1)]
	return dom.Extraction{Context: page.Document, URL: page.URL, Text: page.Text}, nil
}

// A status is only told with the text of the document it was sent for.
func TestFetchStatusIsOfTheDocumentWhoseTextIsReturned(t *testing.T) {
	page := func(document, ready string) Page {
		p := Page{URL: "https://news.example/story", Text: "word", DocumentReadyState: ready, Document: testDocument}
		p.Document.ContextID = document
		return p
	}
	first, next := page("1", "complete"), page("2", "complete")
	load := func(status int) Event { return Event{Kind: EventLoadEnd, Aux: status} }
	for name, tc := range map[string]struct {
		events []Event
		pages  []Page
		status int
		source string
	}{
		"one document":                              {[]Event{load(403)}, []Page{first}, 403, "load_event"},
		"both documents loaded":                     {[]Event{load(403), load(200)}, []Page{first, next}, 200, "load_event"},
		"replaced while it settled":                 {[]Event{load(200)}, []Page{first, next}, 0, "unknown_document_replaced_after_load"},
		"replaced between the read and the extract": {[]Event{load(200)}, []Page{first, first, next}, 0, "unknown_document_replaced_after_load"},
		"replaced before the loaded one was named":  {[]Event{load(200)}, []Page{page("2", "interactive"), next}, 0, "unknown_loaded_document_not_identified"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := &navigatingSession{fakeSession: fakeSession{events: make(chan Event, 2)}, pages: tc.pages}
			for _, ev := range tc.events {
				s.events <- ev
			}
			out, f := run(context.Background(), s, "", "fetch-test", first.URL)
			if f != nil {
				t.Fatal(f)
			}
			if out.httpStatus != tc.status || out.statusSource != tc.source {
				t.Fatalf("status = %d from %s, want %d from %s", out.httpStatus, out.statusSource, tc.status, tc.source)
			}
		})
	}
}
