package main

import (
	"context"
	"fmt"
	"net"
	"slices"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/egress"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	siteVerdictLife   = 30 * time.Second
	siteFailureLife   = 5 * time.Second
	siteLookupTimeout = 5 * time.Second
	siteLookups       = 8
)

// siteRules is one configured set of egress rows and the verdicts reached under
// it. An edit replaces both, so no old verdict outlives its rule.
type siteRules struct {
	rows     []seam.AgentEgress
	verdicts sync.Map // siteHost -> siteVerdict
}

type siteHost struct {
	agent, host string
	port        int
}

type siteVerdict struct {
	err     error
	expires time.Time
}

type siteLookup struct {
	host string
	ips  []net.IPAddr
	err  error
}

// configureSiteRules keeps the gate's rules current with the configuration, so
// a CEF thread never waits for the configuration lock.
func (b *browserWiring) configureSiteRules(authority *config.Authority) {
	apply := func(rows []seam.AgentEgress) {
		current := b.siteRules.Load()
		if current == nil || !slices.EqualFunc(current.rows, rows, sameEgressRow) {
			b.siteRules.Store(&siteRules{rows: rows})
			b.log.Info("browser site rules applied", "module", "browser", "receipt", true, "rows", len(rows))
			go b.siteRulesChanged()
		}
	}
	apply(authority.Current().Config.Security.Egress)
	authority.SubscribeConsumer("browser-site-rules", func(s config.Snapshot) error {
		apply(s.Config.Security.Egress)
		return nil
	})
	// An edit between the first read and the subscription is in Current now.
	apply(authority.Current().Config.Security.Egress)
}

func sameEgressRow(a, b seam.AgentEgress) bool {
	return a.Agent == b.Agent && a.Mode == b.Mode && slices.Equal(a.Allow, b.Allow)
}

// run owns the held requests: one lookup per host at a time, on goroutines of
// its own, and every request settled once.
func (g *siteGate) run() {
	waiting, held := map[string][]siteCheck{}, 0
	slots := make(chan struct{}, siteLookups)
	sweep := time.NewTicker(time.Minute)
	defer sweep.Stop()
	for {
		select {
		case c := <-g.requests:
			_, err, host := g.decide(c)
			switch {
			case err != nil || host == "":
				g.settle(c, nil)
			case held >= siteWaitingLimit:
				g.settle(c, errSiteChecksOverloaded)
			default:
				if waiting[host] == nil {
					go g.lookup(slots, host)
				}
				waiting[host], held = append(waiting[host], c), held+1
			}
		case r := <-g.results:
			for _, c := range waiting[r.host] {
				g.learn(c, r)
				g.settle(c, nil)
			}
			held -= len(waiting[r.host])
			delete(waiting, r.host)
		case <-sweep.C:
			if rules := g.rules(); rules != nil {
				rules.verdicts.Range(func(k, v any) bool {
					if time.Now().After(v.(siteVerdict).expires) {
						rules.verdicts.Delete(k)
					}
					return true
				})
			}
		case <-g.stop:
			g.refuseHeld(waiting)
			return
		}
	}
}

// refuseHeld settles everything still held once the last browser is gone, and
// any worker request that arrives while CEF shuts down.
func (g *siteGate) refuseHeld(waiting map[string][]siteCheck) {
	for _, checks := range waiting {
		for _, c := range checks {
			c.request.Ticket.Settle(false)
		}
	}
	for {
		select {
		case c := <-g.requests:
			c.request.Ticket.Settle(false)
		case <-g.retired:
			return
		}
	}
}

func (g *siteGate) lookup(slots chan struct{}, host string) {
	slots <- struct{}{}
	started := time.Now()
	r := siteLookup{host: host}
	if ip := net.ParseIP(host); ip != nil {
		r.ips = []net.IPAddr{{IP: ip}}
	} else {
		ctx, cancel := context.WithTimeout(context.Background(), siteLookupTimeout)
		r.ips, r.err = g.resolve(ctx, host)
		cancel()
	}
	<-slots
	g.log.Debug("browser site check resolved", "module", "browser", "host", host, "addresses", len(r.ips),
		"wait_ms", time.Since(started).Milliseconds(), "error", r.err)
	select {
	case g.results <- r:
	case <-g.stop:
	}
}

// learn records the verdict a lookup gives each agent waiting on the host.
func (g *siteGate) learn(c siteCheck, r siteLookup) {
	rules := g.rules()
	if rules == nil {
		return
	}
	for _, d := range c.drivers {
		policy, configured := egress.ConfiguredFor(rules.rows, d.agent)
		if !configured {
			continue
		}
		host, port, needsAddresses, err := policy.Target(c.request.URL)
		if err != nil || !needsAddresses {
			continue
		}
		v := siteVerdict{expires: time.Now().Add(siteVerdictLife)}
		if r.err != nil {
			v = siteVerdict{err: fmt.Errorf("%s could not be resolved for the site check: %w", host, r.err), expires: time.Now().Add(siteFailureLife)}
		} else {
			v.err = policy.Addresses(host, port, r.ips)
		}
		rules.verdicts.Store(siteHost{d.agent, host, port}, v)
		if use := d.relay.Load(); use != nil && v.err == nil {
			use.approve(host, port)
		} else {
			use.refuse(host, port)
		}
	}
}

// settle answers a held request with the verdict in force now. A driver that
// stopped meanwhile no longer blocks anything.
func (g *siteGate) settle(c siteCheck, failure error) {
	blocked, err, undecided := g.decide(c)
	if err == nil && undecided != "" { // no verdict was reached for it
		blocked, err = c.drivers[0], failure
		if err == nil {
			err = errSiteRulesChanged
		}
	}
	switch {
	case err == nil:
		c.permitted()
	case c.request.Ticket == nil && c.commit == nil:
		return // the hook already allowed it; its own request is refused and recorded
	default:
		g.refuse(c, blocked, err)
	}
	c.request.Ticket.Settle(err == nil)
}
