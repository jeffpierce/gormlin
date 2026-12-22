package main

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/egress"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// relayBrowser stands for Chromium: it follows the setting, or not.
type relayBrowser struct {
	mu            sync.Mutex
	mode          cef.ProxyMode
	port          int // the relay in force
	deaf          bool
	gone          chan struct{}
	set, restored int
}

func (b *relayBrowser) ProfileProxy(context.Context, bool) (cef.ProxyMode, error) {
	return b.mode, nil
}
func (b *relayBrowser) Retired() <-chan struct{} { return b.gone }
func (b *relayBrowser) UseRelay(_ context.Context, _ bool, port int) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.set++
	if !b.deaf {
		b.port = port
	}
	return nil
}
func (b *relayBrowser) RestoreProxy(context.Context, bool, cef.ProxyMode) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.restored++
	b.port = 0
	return nil
}
func (b *relayBrowser) ProbeRelay(_ context.Context, _ bool, port int, nonce string) error {
	conn, err := b.connect("127.0.0.1", port)
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(conn, "GET /%s HTTP/1.1\r\nHost: x\r\n\r\n", nonce)
	go func() { _, _ = io.Copy(io.Discard, conn); conn.Close() }()
	return nil
}

// connect opens a connection as Chromium would now.
func (b *relayBrowser) connect(host string, port int) (net.Conn, error) {
	b.mu.Lock()
	relay := b.port
	b.mu.Unlock()
	if relay == 0 {
		return net.Dial("tcp4", net.JoinHostPort(host, fmt.Sprint(port)))
	}
	conn, err := net.Dial("tcp4", fmt.Sprintf("127.0.0.1:%d", relay))
	if err != nil {
		return nil, err
	}
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	_, _ = conn.Write(binary.BigEndian.AppendUint16(append([]byte{5, 1, 0, 5, 1, 0, 3, byte(len(host))}, host...), uint16(port)))
	var answer [12]byte
	if _, err := io.ReadFull(conn, answer[:]); err != nil {
		return nil, err
	}
	if answer[3] != 0 {
		conn.Close()
		return nil, fmt.Errorf("reply %d", answer[3])
	}
	return conn, nil
}

func echoServer(t *testing.T) int {
	t.Helper()
	server, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Close() })
	go func() {
		for {
			conn, err := server.Accept()
			if err != nil {
				return
			}
			go func() { defer conn.Close(); _, _ = io.Copy(conn, conn) }()
		}
	}()
	return server.Addr().(*net.TCPAddr).Port
}

func echoed(conn net.Conn) bool {
	_, _ = conn.Write([]byte("x"))
	var got [1]byte
	_, err := io.ReadFull(conn, got[:])
	return err == nil
}

type relayFixture struct {
	*siteRelays
	browser *relayBrowser
	log     *siteGateLog
	proxy   string
}

func newRelayFixture(t *testing.T) *relayFixture {
	g, log := testSiteGate(t, seam.AgentEgress{Agent: "agent", Mode: seam.EgressDenyPrivate})
	f := &relayFixture{browser: &relayBrowser{mode: cef.ProxySystem, gone: make(chan struct{})}, log: log}
	t.Cleanup(func() { close(f.browser.gone) })
	f.siteRelays = newSiteRelays(g, f.browser, func(agent string) []egress.ConfiguredPolicy {
		policy, _ := egress.ConfiguredFor(g.rules().rows, agent)
		return []egress.ConfiguredPolicy{policy}
	}, func(context.Context) (string, error) { return f.proxy, nil })
	g.onDriversGone = func() { go f.settle() }
	g.start()
	return f
}

func (f *relayFixture) drive(t *testing.T, id int, done chan struct{}) *siteDriver {
	t.Helper()
	d, _ := testDriver(done)
	d.needsRelay = true
	use, joined, err := f.join(context.Background(), d)
	if err != nil {
		t.Fatal(err)
	}
	d.relay.Store(use)
	if _, err := f.gate.drive(id, d); err != nil {
		t.Fatal(err)
	}
	joined()
	return d
}

// An approved name is held to the agent's rules at the connection, also when
// the person's tab opened one to it first. Everything else is the person's.
func TestSiteRelayChecksOnlyWhatTheAgentAskedFor(t *testing.T) {
	f, port, done := newRelayFixture(t), echoServer(t), make(chan struct{})
	public := true
	f.gate.resolve = func(context.Context, string) ([]net.IPAddr, error) {
		if public {
			return []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}}, nil
		}
		return []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}}, nil
	}
	f.drive(t, 7, done)
	url := func(host string) string { return fmt.Sprintf("http://%s:%d/", host, port) }
	f.gate.Check(cef.SiteRequest{BrowserID: 9, Known: true, Hop: cef.SiteHopResource, URL: url("both.example")})
	public = false
	persons, err := f.browser.connect("both.example", port)
	if err != nil || !echoed(persons) {
		t.Fatalf("the person's tab did not reach a private address: %v", err)
	}
	public = true
	asked := cef.SiteRequest{BrowserID: 7, Known: true, Hop: cef.SiteHopResource, URL: url("both.example"), Ticket: &cef.SiteTicket{}}
	if f.gate.Check(asked) != cef.SitePending {
		t.Fatal("the agent's request did not wait for the host's approval")
	}
	f.log.waitFor(t, "state=connection_closed")
	if echoed(persons) {
		t.Error("the agent's request could use a connection to a private address")
	}
	public = false // the second answer
	if _, err := f.browser.connect("BOTH.example", port); err == nil {
		t.Error("an approved name led to a private address")
	}
	f.log.waitFor(t, "hop_kind=connection")
	if f.gate.Check(asked) != cef.SiteAllow {
		t.Error("the approved host was looked up again within its verdict's life")
	}
	for _, host := range []string{"persons.example", "nobody.localhost"} {
		if conn, err := f.browser.connect(host, port); err != nil || !echoed(conn) {
			t.Errorf("%s: %v", host, err)
		}
	}

	// The end puts the setting back and cuts nothing.
	open, err := f.browser.connect("persons.example", port)
	if err != nil {
		t.Fatal(err)
	}
	close(done)
	f.log.waitFor(t, "state=ended")
	if !echoed(open) {
		t.Error("the end of the driving cut an open connection")
	}
	if f.browser.restored != 1 || f.browser.port != 0 {
		t.Error("the earlier setting is not back")
	}
}

func TestSiteRelayIsProvenBeforeTheAgentActs(t *testing.T) {
	f := newRelayFixture(t)
	f.browser.deaf = true
	d, _ := testDriver(make(chan struct{}))
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	if _, _, err := f.join(ctx, d); err == nil || !strings.Contains(err.Error(), "did not follow the setting") || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("the agent was let through without the relay: %v", err)
	}
	f.log.waitFor(t, "state=not_in_force")
	if f.browser.restored != 1 {
		t.Error("the setting stayed after the failure")
	}
	// A driver without a relay gets nothing approved.
	d.needsRelay = true
	if _, err := f.gate.drive(7, d); err != nil {
		t.Fatal(err)
	}
	f.gate.rules().verdicts.Store(siteHost{"agent", "public.example", 80}, siteVerdict{expires: time.Now().Add(time.Minute)})
	if f.gate.Check(cef.SiteRequest{BrowserID: 7, Known: true, Hop: cef.SiteHopResource, URL: "http://public.example/"}) != cef.SiteDeny {
		t.Error("a request left without the relay")
	}
}

func TestSiteRelayLeavesAProxyAlone(t *testing.T) {
	f := newRelayFixture(t)
	f.proxy = "fixed"
	f.drive(t, 7, make(chan struct{}))
	f.drive(t, 8, make(chan struct{}))
	line := f.log.waitFor(t, "effect=address_check_covers_only_the_lookup")
	if strings.Count(line, "state=not_used") != 1 || f.browser.set != 0 {
		t.Fatalf("setting changed %d times: %s", f.browser.set, line)
	}
	if got := f.gate.Check(cef.SiteRequest{BrowserID: 7, Known: true, Hop: cef.SiteHopResource, URL: "http://public.example/", Ticket: &cef.SiteTicket{}}); got != cef.SitePending {
		t.Fatalf("verdict %v, want a lookup", got)
	}
}
