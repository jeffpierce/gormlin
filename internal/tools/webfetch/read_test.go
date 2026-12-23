package webfetch

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// Another tool's load closes its browser, also when the call is cancelled, and
// the site rules refuse it before a browser opens.
func TestReadClosesBrowserAndKeepsSiteRules(t *testing.T) {
	const page = "https://html.duckduckgo.com/html/?q=x"
	s := &fakeSession{events: make(chan Event, 1), page: Page{URL: page, Text: "extracted", DocumentReadyState: "complete"}}
	s.events <- Event{Kind: EventLoadEnd, Aux: 200}
	if at, text, err := read(context.Background(), fakeOpener{s}, newGate(), nil, "call", page); err != nil || text != "extracted" || at != page || !s.closed {
		t.Fatalf("text=%q err=%v closed=%v", text, err, s.closed)
	}

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	s = &fakeSession{events: make(chan Event)}
	if _, _, err := read(ctx, fakeOpener{s}, newGate(), nil, "call", page); err == nil || !s.closed {
		t.Fatalf("cancelled: err=%v closed=%v", err, s.closed)
	}

	refuse := func(context.Context, string, string) error { return errors.New("blocked by a site rule") }
	s = &fakeSession{events: make(chan Event)}
	short, stop := context.WithTimeout(context.Background(), time.Second)
	defer stop()
	if _, _, err := read(short, fakeOpener{s}, newGate(), refuse, "call", page); err == nil || !strings.Contains(err.Error(), "blocked by a site rule") || s.closed {
		t.Fatalf("refused: err=%v opened=%v", err, s.closed)
	}
}
