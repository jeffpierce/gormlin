package main

import (
	"context"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/browser/sitesocks"
	"github.com/jeffpierce/gormlin/internal/egress"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// siteRelay carries the connections of one visible profile while an agent with
// site rules drives a tab of it. Chromium would resolve an approved name again
// and connect wherever the second answer points; the relay resolves, checks and
// dials itself. The person's tabs share the profile, so every connection is
// theirs unless a request of the agent was approved for its host.
type siteRelay struct {
	log      *relayLog
	gate     *siteGate
	policies func(agent string) []egress.ConfiguredPolicy
	private  bool
	listener *sitesocks.Listener
	uses     atomic.Pointer[[]*siteRelayUse] // replaced, never edited
	probes   sync.Map                        // nonce -> chan bool: it came through the relay
	over     atomic.Bool                     // the profile no longer uses it
	drained  chan struct{}                   // closed when its last connection has ended

	refusalMu    sync.Mutex
	refusals     map[relayHost]relayRefusal // the last one
	personAsked  sync.Map                   // relayHost -> true
	personHosts  atomic.Int64
	nobodyLogged sync.Map // relayHost -> true
}

type relayHost struct {
	host string
	port int
}

func (h relayHost) url() string {
	scheme := "http://"
	if h.port == 443 {
		scheme = "https://"
	}
	return scheme + net.JoinHostPort(h.host, strconv.Itoa(h.port)) + "/"
}

// relayRefusal is a host's last refused connection; told is when the agent last
// heard of one, turn its place among siteGate.turns.
type relayRefusal struct {
	turn uint64
	told time.Time
	err  error
}

// siteRelayUse is one operation's part in a relay.
type siteRelayUse struct {
	relay     *siteRelay
	operation seam.OpaqueID
	agent     string
	pending   int      // drivers about to start; siteRelayProfile.turn guards it
	asked     sync.Map // relayHost -> whether a request of this agent was approved for it; false while undecided
}

// relayAskTime is how long a connection waits for a request to name its host.
// Chromium starts connecting for a navigation a few milliseconds before it asks
// whether the page may load.
const relayAskTime = 150 * time.Millisecond

// relayTellEvery is how often refused connections to one host are recorded.
const relayTellEvery = 2 * time.Second

// relayPersonHosts bounds the hosts remembered for the person's tabs. Past it a
// host counts as one nobody asked for.
const relayPersonHosts = 8192

func newRelayHost(host string, port int) relayHost {
	if ip := net.ParseIP(host); ip != nil {
		return relayHost{ip.String(), port}
	}
	return relayHost{strings.ToLower(host), port}
}

func (u *siteRelayUse) covers(host string, port int) bool {
	return u.approved(newRelayHost(host, port)) && u.standing()
}

// standing reports that connections are still checked as they were when the use
// began: the relay carries them, and looks at what this use was approved for.
func (u *siteRelayUse) standing() bool {
	return u != nil && !u.relay.over.Load() && slices.Contains(*u.relay.uses.Load(), u)
}

func (u *siteRelayUse) approved(key relayHost) bool {
	approved, ok := u.asked.Load(key)
	return ok && approved.(bool)
}

// ask holds connections to the host until the agent's request is decided. CEF
// threads.
func (u *siteRelayUse) ask(host string, port int) {
	u.asked.LoadOrStore(newRelayHost(host, port), false)
}

// allow names a host whose name alone settled it, an address the rules list. A
// connection to it needs no wait.
func (u *siteRelayUse) allow(host string, port int) {
	if u != nil && host != "" {
		u.asked.LoadOrStore(newRelayHost(host, port), true)
	}
}

// refuse leaves the host to the person's tabs, unless it was approved before.
func (u *siteRelayUse) refuse(host string, port int) {
	if u != nil {
		u.asked.CompareAndDelete(newRelayHost(host, port), false)
	}
}

// approve puts the agent's check on every connection to the host, the open ones
// too: Chromium reuses a connection the person's tab opened. The approval is
// stored first, so a connection being made meets it as well.
func (u *siteRelayUse) approve(host string, port int) {
	if before, _ := u.asked.Swap(newRelayHost(host, port), true); before != true {
		u.relay.listener.Recheck()
	}
}

// driven reports whether a tab is still under the use.
func (u *siteRelayUse) driven(g *siteGate) bool {
	for _, d := range *g.drivers.Load() {
		if d.relay.Load() == u && d.active() {
			return true
		}
	}
	return false
}

// policiesFor are the rules a connection has to pass: those of every agent a
// request to the host was approved for.
func (r *siteRelay) policiesFor(host string, port int) []egress.ConfiguredPolicy {
	var checks []egress.ConfiguredPolicy
	key, approved := newRelayHost(host, port), false
	for _, use := range *r.uses.Load() {
		if use.approved(key) && use.driven(r.gate) {
			checks = append(checks, r.policies(use.agent)...)
			approved = true
		}
	}
	if approved {
		return checks
	}
	if _, ok := r.personAsked.Load(key); ok {
		return nil
	}
	return r.policiesForUnaskedHost(key)
}

// awaitRequest holds a connection until it is known whose request it is for: an
// undecided one of an agent is decided within siteLookupTimeout.
func (r *siteRelay) awaitRequest(ctx context.Context, host string, port int) {
	key, started := newRelayHost(host, port), time.Now()
	for ctx.Err() == nil {
		undecided := false
		for _, use := range *r.uses.Load() {
			if use.approved(key) {
				return
			}
			_, asked := use.asked.Load(key)
			undecided = undecided || asked && use.driven(r.gate)
		}
		_, person := r.personAsked.Load(key)
		waited := time.Since(started)
		if !undecided && (person || waited > relayAskTime) || waited > 2*siteLookupTimeout {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// policiesForUnaskedHost answers for a connection to a host no request asked
// for: a WebSocket, or one Chromium opens ahead of time. The relay cannot tell
// whose page it is for, so it goes through unchecked, as the operator ruled on
// 2026-12-21.
func (r *siteRelay) policiesForUnaskedHost(key relayHost) []egress.ConfiguredPolicy {
	if _, logged := r.nobodyLogged.LoadOrStore(key, true); !logged {
		r.log.debug("connection_nobody_asked_for", "host", key.host, "port", key.port, "effect", "connected_unchecked")
	}
	return nil
}

// askedByPerson remembers the host of a request no agent drives. CEF threads.
func (r *siteRelay) askedByPerson(raw string) {
	host, port, _, _ := egress.ConfiguredPolicy{}.Target(raw)
	if host == "" || r.personHosts.Load() >= relayPersonHosts {
		return
	}
	if _, known := r.personAsked.LoadOrStore(newRelayHost(host, port), true); !known {
		r.personHosts.Add(1)
	}
}

// resolve answers localhost names as Chromium does, without asking the system.
func (r *siteRelay) resolve(ctx context.Context, host string) ([]net.IPAddr, error) {
	name := strings.ToLower(strings.TrimSuffix(host, "."))
	if name == "localhost" || strings.HasSuffix(name, ".localhost") {
		return []net.IPAddr{{IP: net.IPv4(127, 0, 0, 1)}, {IP: net.IPv6loopback}}, nil
	}
	return r.gate.resolve(ctx, host)
}

// closeWith closes the relay with the engine, unless its last connection ends
// first.
func (r *siteRelay) closeWith(engine <-chan struct{}) {
	select {
	case <-engine:
		r.listener.Close()
	case <-r.drained:
	}
}

// keepRefusal remembers the host's latest refusal, whatever order the
// connections report in, and says whether the agent is due to hear of it.
func (r *siteRelay) keepRefusal(key relayHost, turn uint64, err error) (tell bool) {
	r.refusalMu.Lock()
	defer r.refusalMu.Unlock()
	last := r.refusals[key]
	if turn > last.turn {
		last.turn, last.err = turn, err
	}
	if tell = time.Since(last.told) >= relayTellEvery; tell {
		last.told = time.Now()
	}
	r.refusals[key] = last
	return tell
}

// refusedSince returns why a connection to the host was refused after turn.
func (r *siteRelay) refusedSince(key relayHost, turn uint64) error {
	r.refusalMu.Lock()
	defer r.refusalMu.Unlock()
	if last := r.refusals[key]; last.turn > turn {
		return last.err
	}
	return nil
}

// refused records a connection the relay did not make, or closed. It cannot tell
// what the connection was for, so whether it stopped a page is Chromium's to say
// (mainPageFailed).
func (r *siteRelay) refused(host string, port int, open bool, err error) {
	key, turn := newRelayHost(host, port), r.gate.turns.Add(1)
	if open {
		// It may have been the person's, and the agent's next request to the host
		// opens a new one, so the agent is not told of a refusal.
		r.log.info("connection_closed", "host", host, "port", port, "cause", err.Error(), "effect", "next_request_connects_again_under_the_check")
		return
	}
	if !r.keepRefusal(key, turn, err) {
		return // Chromium tries again several times at once; the listener counts them
	}
	for id, d := range *r.gate.drivers.Load() {
		use := d.relay.Load()
		if use == nil || use.relay != r || !d.active() {
			continue
		}
		if use.approved(key) {
			request := cef.SiteRequest{BrowserID: id, Known: true, Hop: cef.SiteHopConnection, URL: key.url()}
			r.gate.record(func() { r.gate.recordBlockAs(request, d, err, "connection_refused") })
			return
		}
	}
	r.log.info("connection_refused", "host", host, "port", port, "cause", err.Error(), "effect", "no_driven_tab_left_to_tell")
}

// mainPageFailed hears from Chromium that a tab's main page did not load. When
// the relay refused a connection to its host on the way, that refusal ends the
// navigation.
func (g *siteGate) mainPageFailed(browserID int, raw string) {
	d := (*g.drivers.Load())[browserID]
	if !d.active() {
		return
	}
	use, page := d.relay.Load(), d.page.Load()
	host, port, _, _ := egress.ConfiguredPolicy{}.Target(raw)
	if use == nil || page == nil || page.host != newRelayHost(host, port) || !use.approved(page.host) {
		return
	}
	if err := use.relay.refusedSince(page.host, page.turn); err != nil {
		g.recordBlockAs(cef.SiteRequest{BrowserID: browserID, Known: true, Hop: cef.SiteHopNavigation, URL: raw}, d, err, "connection_refused")
	}
}
