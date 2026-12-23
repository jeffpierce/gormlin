package main

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/tools/webfetch"
)

// A refusal is known where it is raised, before the pump has passed it on, and
// a later one neither replaces it nor blocks the CEF thread that raises it.
func TestFetchSiteRefusalIsKnownBeforeThePumpPassesItOn(t *testing.T) {
	s := &cefFetchSession{refused: make(chan webfetch.Event, 1)} // no pump runs
	if got := s.SiteRefusal(); got != (webfetch.Event{}) {
		t.Fatalf("a refusal before any: %+v", got)
	}
	s.rulesArrived()
	first := s.SiteRefusal()
	if first.Kind != webfetch.EventSiteRefused || first.Aux != 1 || first.Text == "" {
		t.Fatalf("refusal = %+v", first)
	}
	s.refuse(webfetch.Event{Kind: webfetch.EventSiteRefused, Text: "later"})
	if got := s.SiteRefusal(); got != first || len(s.refused) != 1 {
		t.Fatalf("refusal = %+v with %d on the way, want the first and one", got, len(s.refused))
	}
}
