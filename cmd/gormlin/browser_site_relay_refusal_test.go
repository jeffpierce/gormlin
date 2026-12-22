package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/cef"
)

// A refused connection ends the navigation once Chromium says the page failed,
// and only if it was refused on the way to that page: the connection may have
// been a resource's or another tab's.
func TestSiteRelayRefusalEndsAFailedNavigation(t *testing.T) {
	f, port := newRelayFixture(t), echoServer(t)
	d := f.drive(t, 7, make(chan struct{}))
	f.gate.rules().verdicts.Store(siteHost{"agent", "rebind.example", port}, siteVerdict{expires: time.Now().Add(time.Minute)})
	d.relay.Load().approve("rebind.example", port)
	f.gate.resolve = func(context.Context, string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}}, nil
	}
	refuse := func() {
		if _, err := f.browser.connect("rebind.example", port); err == nil {
			t.Fatal("the connection was made")
		}
	}
	url := fmt.Sprintf("http://rebind.example:%d/", port)
	navigate := func() {
		if f.gate.Check(cef.SiteRequest{BrowserID: 7, Known: true, Hop: cef.SiteHopNavigation, URL: url}) != cef.SiteAllow {
			t.Fatal("the approved page was not let through")
		}
	}
	ended := func(refused <-chan struct{}) bool { // the plain refusal is queued off this thread
		time.Sleep(50 * time.Millisecond)
		return isClosed(refused)
	}
	refused, stop := d.sink.awaitRefusal(d.operation, d.tabID)
	defer stop()

	refuse() // before the navigation: not its connection
	navigate()
	f.gate.mainPageFailed(7, url)
	if ended(refused) {
		t.Fatal("a connection refused before the navigation ended it")
	}
	navigate()
	refuse() // perhaps a resource's: the page may still come over an open connection
	if ended(refused) {
		t.Fatal("a refused connection ended a navigation that had not failed")
	}
	f.gate.mainPageFailed(7, "http://other.example/")
	if ended(refused) {
		t.Fatal("another page's failure ended the navigation")
	}
	f.gate.mainPageFailed(7, url)
	if !ended(refused) {
		t.Fatal("the navigation did not learn that its connection was refused")
	}
}

// Connections are refused side by side, so an older refusal can report last.
func TestSiteRelayKeepsTheLatestRefusal(t *testing.T) {
	r := siteRelay{refusals: map[relayHost]relayRefusal{}}
	key, newest := newRelayHost("rebind.example", 80), errors.New("newest")
	r.keepRefusal(key, 9, newest)
	var done sync.WaitGroup
	for turn := range uint64(9) {
		done.Go(func() { r.keepRefusal(key, turn, errors.New("older")) })
	}
	done.Wait()
	if got := r.refusedSince(key, 8); got != newest {
		t.Errorf("a page asked for before the newest refusal got %v", got)
	}
	if got := r.refusedSince(key, 9); got != nil {
		t.Errorf("a page asked for after it got %v", got)
	}
}

func TestSiteRelayIsForgottenOnceDrained(t *testing.T) {
	r, returned := &siteRelay{drained: make(chan struct{})}, make(chan struct{})
	go func() { r.closeWith(make(chan struct{})); close(returned) }()
	close(r.drained)
	select {
	case <-returned:
	case <-time.After(3 * time.Second):
		t.Fatal("the relay is still held for the engine's end")
	}
}
