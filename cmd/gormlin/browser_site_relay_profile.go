package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/browser/sitesocks"
	"github.com/jeffpierce/gormlin/internal/egress"
)

const (
	relaySettleTime  = 5 * time.Second        // for Chromium to follow the setting
	relayProbeEvery  = 100 * time.Millisecond // between requests that test it
	relayConnections = 1024                   // Chromium opened about 250 at once through one proxy (CEF 158, Windows)
)

var errSiteRelayMissing = errors.New("this tab's connections are not under the address check")

// relayHostBrowser is what the relays need of cef.Host.
type relayHostBrowser interface {
	ProfileProxy(ctx context.Context, private bool) (cef.ProxyMode, error)
	UseRelay(ctx context.Context, private bool, port int) error
	RestoreProxy(ctx context.Context, private bool, mode cef.ProxyMode) error
	ProbeRelay(ctx context.Context, private bool, port int, nonce string) error
	Retired() <-chan struct{}
}

// siteRelays owns the relays of the ordinary and the private profile.
type siteRelays struct {
	gate     *siteGate
	host     relayHostBrowser
	policies func(agent string) []egress.ConfiguredPolicy
	// systemProxy names the proxy the system tells Chromium to use, or "".
	systemProxy func(context.Context) (string, error)
	profiles    [2]siteRelayProfile
}

// siteRelayRefs are the relays in use, for CEF threads.
type siteRelayRefs [2]atomic.Pointer[siteRelay]

func (s *siteRelayRefs) publish(private bool, r *siteRelay) {
	if private {
		s[1].Store(r)
		return
	}
	s[0].Store(r)
}

func (s *siteRelayRefs) askedByPerson(url string) {
	for i := range s {
		if r := s[i].Load(); r != nil {
			r.askedByPerson(url)
		}
	}
}

// siteRelayProfile is one profile's relay. turn holds one token; whoever has it
// starts or ends the relay.
type siteRelayProfile struct {
	private bool
	turn    chan struct{}
	relay   *siteRelay
	before  cef.ProxyMode // the setting to put back
	proxied *siteRelayUse // the last operation a proxy kept without a relay
}

func newSiteRelays(g *siteGate, host relayHostBrowser, policies func(string) []egress.ConfiguredPolicy, systemProxy func(context.Context) (string, error)) *siteRelays {
	s := &siteRelays{gate: g, host: host, policies: policies, systemProxy: systemProxy}
	for i := range s.profiles {
		s.profiles[i].private, s.profiles[i].turn = i == 1, make(chan struct{}, 1)
	}
	return s
}

func (s *siteRelays) profile(private bool) *siteRelayProfile {
	if private {
		return &s.profiles[1]
	}
	return &s.profiles[0]
}

// join puts the operation under the profile's relay and returns once the relay
// is proven in force. The caller starts driving, then calls joined.
func (s *siteRelays) join(ctx context.Context, d *siteDriver) (use *siteRelayUse, joined func(), err error) {
	p := s.profile(d.private)
	select {
	case p.turn <- struct{}{}:
	case <-ctx.Done():
		return nil, nil, fmt.Errorf("browser: the address check of this tab's connections was not ready in time: %w", ctx.Err())
	}
	defer func() { <-p.turn }()
	if p.relay != nil {
		// A private profile can close and open anew without it, and the setting
		// is not only this host's to change.
		if err = p.relay.await(ctx, s.host, true); err != nil {
			s.end(p, "no_longer_in_force: "+err.Error())
		}
	}
	if p.relay == nil {
		if use, err = s.start(ctx, p, d); err != nil {
			return nil, nil, err
		}
		if use != nil {
			return use, func() {}, nil
		}
	}
	uses := *p.relay.uses.Load()
	for _, u := range uses {
		if u.operation == d.operation && u.agent == d.agent {
			use = u
		}
	}
	if use == nil {
		use = &siteRelayUse{relay: p.relay, operation: d.operation, agent: d.agent}
		next := append(slices.Clone(uses), use)
		p.relay.uses.Store(&next)
	}
	use.pending++
	return use, func() {
		p.turn <- struct{}{}
		use.pending--
		<-p.turn
		go s.settle() // the operation may have ended meanwhile
	}, nil
}

// start sends the profile's connections through a new relay. A use it returns
// has none, because a proxy already picks the addresses.
func (s *siteRelays) start(ctx context.Context, p *siteRelayProfile, d *siteDriver) (*siteRelayUse, error) {
	log := &relayLog{log: s.gate.log, private: p.private}
	mode, err := s.host.ProfileProxy(ctx, p.private)
	if err != nil {
		return nil, err
	}
	proxy := ""
	switch mode {
	case cef.ProxyConfigured:
		proxy = "browser_setting"
	case cef.ProxyRelay: // an earlier one could not be taken back
		mode = cef.ProxySystem
		fallthrough
	case cef.ProxySystem:
		if proxy, err = s.systemProxy(ctx); err != nil {
			return nil, fmt.Errorf("browser: whether your system uses a proxy could not be read, so this tab's connections cannot be checked: %w", err)
		}
	}
	if proxy != "" {
		if p.proxied == nil || p.proxied.operation != d.operation || p.proxied.agent != d.agent {
			p.proxied = &siteRelayUse{operation: d.operation, agent: d.agent}
			log.info("not_used", "operation_id", d.operation, "agent_id", d.agent, "cause", "proxy_configured", "proxy", proxy,
				"effect", "address_check_covers_only_the_lookup")
		}
		return p.proxied, nil
	}
	r := &siteRelay{log: log, gate: s.gate, policies: s.policies, private: p.private}
	r.uses.Store(&[]*siteRelayUse{})
	r.listener, err = sitesocks.Listen(sitesocks.Options{Log: s.gate.log, Resolve: r.resolve, Policies: r.policiesFor, Before: r.awaitRequest,
		Refused: r.refused, Limit: relayConnections, Probed: r.probed})
	if err != nil {
		return nil, err
	}
	log.port = r.listener.Port()
	go func() { <-s.host.Retired(); r.listener.Close() }()
	started := time.Now()
	s.gate.relays.publish(p.private, r)
	if err = s.host.UseRelay(ctx, p.private, log.port); err == nil {
		err = r.await(ctx, s.host, true)
	}
	if err != nil {
		p.relay, p.before = r, mode
		s.end(p, "not_in_force")
		log.warn("not_in_force", "operation_id", d.operation, "agent_id", d.agent, "cause", err.Error(),
			"waited_ms", time.Since(started).Milliseconds(), "effect", "the_action_was_refused")
		return nil, fmt.Errorf("browser: this tab's connections could not be put under the address check: %w", err)
	}
	p.relay, p.before = r, mode
	log.info("in_force", "operation_id", d.operation, "agent_id", d.agent, "took_ms", time.Since(started).Milliseconds(),
		"cause", "agent_with_site_rules_drives_a_tab", "effect", "the_profiles_new_connections_go_through_the_relay")
	return nil, nil
}

// settle ends what no driven tab needs any more: an operation's use, and with
// the last one the relay.
func (s *siteRelays) settle() {
	for i := range s.profiles {
		p := &s.profiles[i]
		p.turn <- struct{}{}
		if p.relay != nil {
			left := slices.DeleteFunc(slices.Clone(*p.relay.uses.Load()), func(u *siteRelayUse) bool { return u.pending == 0 && !u.driven(s.gate) })
			p.relay.uses.Store(&left)
			if len(left) == 0 {
				s.end(p, "no_driven_tab_left")
			}
		}
		<-p.turn
	}
}

// end puts the earlier setting back. Connections open through the relay go on
// until they end by themselves. A setting that will not go back leaves the
// relay up, checking nothing, so the person's tabs keep loading.
func (s *siteRelays) end(p *siteRelayProfile, cause string) {
	r, started := p.relay, time.Now()
	p.relay = nil
	r.over.Store(true)
	s.gate.relays.publish(p.private, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 2*relaySettleTime)
	defer cancel()
	err := s.host.RestoreProxy(ctx, p.private, p.before)
	if err == nil {
		err = r.await(ctx, s.host, false)
	}
	if errors.Is(err, cef.ErrProfileGone) {
		err = nil
	}
	select {
	case <-s.host.Retired():
		return // the engine is gone, and its profiles with it
	default:
	}
	var dispatch *cef.DispatchError
	if errors.As(err, &dispatch) && dispatch.Code == "shutting_down" {
		r.log.info("setting_left", "cause", "gormlin_is_closing", "effect", "the_next_start_puts_the_earlier_setting_back")
		return
	}
	if err != nil {
		r.log.warn("still_listening", "cause", err.Error(), "waited_ms", time.Since(started).Milliseconds(),
			"effect", "the_profiles_connections_may_still_go_through_the_relay_unchecked")
		return
	}
	r.log.info("ended", "took_ms", time.Since(started).Milliseconds(), "cause", cause, "effect", "earlier_setting_is_back_and_open_connections_go_on")
	go r.listener.Drain()
}

// await sends requests to the relay's own port until one comes the wanted way.
// Chromium's network process learns the setting some time after it is set.
func (r *siteRelay) await(ctx context.Context, host relayHostBrowser, relayed bool) error {
	ctx, cancel := context.WithTimeout(ctx, relaySettleTime)
	defer cancel()
	nonce, came := rand.Text(), make(chan bool, 64)
	r.probes.Store(nonce, came)
	defer r.probes.Delete(nonce)
	other := 0
	for {
		if err := host.ProbeRelay(ctx, r.private, r.log.port, nonce); err != nil {
			return err
		}
		again := time.After(relayProbeEvery)
		for waiting := true; waiting; {
			select {
			case got := <-came:
				if got == relayed {
					return nil
				}
				other++
			case <-again:
				waiting = false
			case <-ctx.Done():
				return fmt.Errorf("Chromium did not follow the setting within %s (%d test requests came the other way): %w", relaySettleTime, other, ctx.Err())
			}
		}
	}
}

func (r *siteRelay) probed(nonce string, relayed bool) {
	if came, ok := r.probes.Load(nonce); ok {
		select {
		case came.(chan bool) <- relayed:
		default:
		}
	}
}
