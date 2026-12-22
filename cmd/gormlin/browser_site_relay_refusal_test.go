package main

import (
	"context"
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/cef"
)

// The relay's refusal of a main page's connection ends the navigation, also
// right after another refusal of the same host.
func TestSiteRelayRefusalEndsTheNavigation(t *testing.T) {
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
	ended := func(refused <-chan struct{}) bool {
		select {
		case <-refused:
			return true
		case <-time.After(500 * time.Millisecond):
			return false
		}
	}
	refused, stop := d.sink.awaitRefusal(d.operation)
	defer stop()
	refuse()
	if ended(refused) {
		t.Fatal("a resource's refused connection ended the navigation")
	}
	url := fmt.Sprintf("http://rebind.example:%d/", port)
	if f.gate.Check(cef.SiteRequest{BrowserID: 7, Known: true, Hop: cef.SiteHopNavigation, URL: url}) != cef.SiteAllow {
		t.Fatal("the approved page was not let through")
	}
	refuse()
	if !ended(refused) {
		t.Fatal("the navigation did not learn that its connection was refused")
	}
	// A page that came is no longer on its way.
	again, stopAgain := d.sink.awaitRefusal(d.operation)
	defer stopAgain()
	for _, hop := range []cef.SiteHop{cef.SiteHopNavigation, cef.SiteHopCommit} {
		f.gate.Check(cef.SiteRequest{BrowserID: 7, Known: true, Hop: hop, URL: url})
	}
	refuse()
	if ended(again) {
		t.Error("a connection refused after the page came ended a navigation")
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
