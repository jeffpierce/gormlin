package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/url"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/browser/origin"
	"github.com/jeffpierce/gormlin/internal/egress"
)

// opaqueInitiator is how Chromium writes an origin with no site.
const opaqueInitiator = "null"

const (
	siteWaitingLimit = 256
)

var (
	errSiteChecksOverloaded = errors.New("too many requests are waiting for a site check")
	errSiteRulesChanged     = errors.New("the site rules changed during the check")
)

// siteGate applies the configured site rules to browsers an agent drives. Check
// runs on CEF's UI and IO threads, so everything it reads is an atomic pointer
// or a lock-free map, and a name it has no verdict for goes to run, which owns
// DNS. The agent's tool goroutines change the drivers (browser_site_drivers.go).
type siteGate struct {
	log     *slog.Logger
	rules   func() *siteRules
	resolve func(context.Context, string) ([]net.IPAddr, error)
	// onBlocked runs off CEF threads for every refusal, after it is recorded.
	onBlocked func(siteCheck, *siteDriver)
	// onReleased runs when a browser that is still open leaves the site rules.
	onReleased func(browserID int)
	// operatorTabOn reports a tab no agent drives on this origin.
	operatorTabOn func(origin string, private bool) bool

	// onDriversGone runs after a driver left, on CEF's threads too.
	onDriversGone func()
	relays        siteRelayRefs
	turns         atomic.Uint64 // orders pages asked for and refused connections; clocks can stand still

	drivers  atomic.Pointer[map[int]*siteDriver] // by CEF browser ID; replaced, never edited
	requests chan siteCheck
	results  chan siteLookup
	records  chan func()
	stop     chan struct{}
	stopOnce sync.Once
	retired  <-chan struct{}

	watchMu sync.Mutex
	watched map[siteWatch]bool // lifetimes whose end releases their drivers
}

// siteWatch is one operation's lifetime and one place its refusals wait: an
// operation can drive visible tabs and an invisible browser, which has its own.
type siteWatch struct {
	done <-chan struct{}
	sink *browserSiteBlocks
}

// siteCheck is one request waiting for its host. drivers has one entry, or for
// a shared worker every driven tab on the worker's origin.
type siteCheck struct {
	drivers []*siteDriver
	request cef.SiteRequest
	commit  *siteCommit
	started time.Time
}

func newSiteGate(log *slog.Logger, rules func() *siteRules, retired <-chan struct{}) *siteGate {
	g := &siteGate{log: log, rules: rules, resolve: net.DefaultResolver.LookupIPAddr, retired: retired,
		requests: make(chan siteCheck, siteWaitingLimit), results: make(chan siteLookup),
		records: make(chan func(), 1024), stop: make(chan struct{}), watched: map[siteWatch]bool{}}
	g.drivers.Store(&map[int]*siteDriver{})
	return g
}

// start runs the two workers. The hooks are installed first, so operatorTabOn
// and onBlocked are set before any request can need them.
func (g *siteGate) start() {
	go g.run()
	go func() {
		for {
			select {
			case record := <-g.records:
				record()
			case <-g.retired:
				return
			}
		}
	}()
}

// Check answers one CEF request from memory, or holds it until run decides.
func (g *siteGate) Check(r cef.SiteRequest) cef.SiteVerdict {
	drivers := g.driversFor(r)
	if len(drivers) == 0 {
		g.relays.askedByPerson(r.URL)
		return cef.SiteAllow
	}
	c := siteCheck{drivers: drivers, request: r, started: time.Now()}
	if r.Hop == cef.SiteHopCommit {
		c.commit = &siteCommit{url: r.URL, settled: make(chan struct{})}
		drivers[0].commit.Store(c.commit)
	}
	drivers[0].heads(r, &g.turns)
	blocked, err, undecided := g.decide(c)
	if err != nil {
		g.refuse(c, blocked, err)
		return cef.SiteDeny
	}
	if undecided == "" {
		c.permitted()
		return cef.SiteAllow
	}
	select {
	case g.requests <- c:
	default:
		if r.Ticket != nil || c.commit != nil {
			g.refuse(c, drivers[0], errSiteChecksOverloaded)
			return cef.SiteDeny
		}
		return cef.SiteAllow // its request asks again and is held
	}
	if r.Ticket != nil {
		return cef.SitePending
	}
	return cef.SiteAllow // the request or the commit after this hook decides
}

func (c siteCheck) permitted() {
	c.commit.settle(nil)
	if c.request.Hop != cef.SiteHopWorker && c.request.Hop != cef.SiteHopPopup {
		c.drivers[0].actsFor(c.request)
	}
}

// driversFor finds who drives the browser behind a request. A shared worker's
// request names only its origin: it is the agent's while a page of that origin
// is, or was, in a tab the running operation drives. A worker with an opaque
// origin (a data: SharedWorker) could be anyone's, so every agent's rules hold
// it: allowing it would let a driven page reach any site through one.
func (g *siteGate) driversFor(r cef.SiteRequest) []*siteDriver {
	all := *g.drivers.Load()
	if r.Hop != cef.SiteHopWorker || r.BrowserID != 0 {
		if d := all[r.BrowserID]; d.active() {
			return []*siteDriver{d}
		}
		if !r.Known && len(all) > 0 {
			g.logUnattributed(all, r, "browser_unknown")
		}
		return nil
	}
	from, matched := origin.Of(r.Initiator), []*siteDriver(nil)
	opaque := r.Initiator == opaqueInitiator
	if from == origin.Unreadable && !opaque {
		if len(all) > 0 {
			g.logUnattributed(all, r, "worker_origin_unknown")
		}
		return nil
	}
	for _, d := range all {
		if _, ok := d.origins.Load(from); (ok || opaque) && d.active() && !d.headless && d.private == r.PrivateProfile {
			matched = append(matched, d)
		}
	}
	return matched
}

// decide applies the rules that need no lookup: the first refusal wins.
// undecided names a host whose addresses have no current verdict.
func (g *siteGate) decide(c siteCheck) (blocked *siteDriver, err error, undecided string) {
	rules := g.rules()
	if rules == nil {
		return nil, nil, ""
	}
	for _, d := range c.drivers {
		policy, configured := egress.ConfiguredFor(rules.rows, d.agent)
		if !configured || !d.active() {
			continue
		}
		host, port, needsAddresses, err := policy.Target(c.request.URL)
		if err != nil {
			return d, err, ""
		}
		if !needsAddresses {
			d.relay.Load().allow(host, port)
			continue
		}
		v, ok := rules.verdicts.Load(siteHost{d.agent, host, port})
		if !ok || time.Now().After(v.(siteVerdict).expires) {
			undecided = host
			if use := d.relay.Load(); use != nil {
				use.ask(host, port)
			}
		} else if v.(siteVerdict).err != nil {
			return d, v.(siteVerdict).err, ""
		} else if use := d.relay.Load(); d.needsRelay && !use.standing() {
			return d, errSiteRelayMissing, ""
		} else if d.needsRelay && !use.covers(host, port) {
			use.ask(host, port)
			undecided = host // learn approves the host, off this thread
		}
	}
	return nil, nil, undecided
}

func siteURLHost(raw string) string {
	if parsed, err := url.Parse(raw); err == nil {
		return parsed.Hostname()
	}
	return ""
}

func (g *siteGate) Stop() { g.stopOnce.Do(func() { close(g.stop) }) }
