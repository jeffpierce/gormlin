package mcpclient

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// subscriptionAckWindow is how long an asked subscription may stay requested
// before it reads not_listening no_acknowledgement. Under the legacy protocol
// it also bounds the resources/subscribe and resources/unsubscribe requests.
const subscriptionAckWindow = 10 * time.Second

// sessionSubscriptions is one session generation's resource subscriptions:
// what the manager wants on it, and what the server made of each ask. It
// lives and dies with its session; a reconnect starts a fresh one.
//
// Under protocol 2026-07-28 the SDK's Subscribe opens a subscriptions/listen
// stream per uri and returns without waiting for anything (mcp/shared.go
// handleSend -> callSubscriptionsListen), so a subscription is requested until
// the server's notifications/subscriptions/acknowledged names its uri
// (subscription_events.go). Under the legacy protocol resources/subscribe is
// an ordinary request whose answer decides.
type sessionSubscriptions struct {
	server     string
	generation uint64
	revision   uint64
	protocol   string
	modern     bool
	offered    bool
	log        *slog.Logger
	hub        *subscriptionHub
	ctx        context.Context
	client     *mcp.ClientSession

	mu       sync.Mutex
	desired  map[string]bool
	records  map[string]*subscription
	held     map[string]bool // uris the SDK holds a listen for (modern only)
	drops    []subscriptionDrop
	notified map[string]bool // uris already logged as not offered
	attempts uint64
	running  bool
	ended    bool
	endedAt  time.Time
	opened   time.Time
	// moved pushes mcp.status when a subscription's state moves (status_push.go); nil in a bare session.
	moved moveFn
}

type subscription struct {
	state, cause string
	observed     time.Time
	asked        time.Time
	attempt      uint64
	pending      bool
	timer        *time.Timer
}

type subscriptionDrop struct {
	uri      string
	accepted bool
}

func newSessionSubscriptions(ctx context.Context, cs *mcp.ClientSession, server string, generation, revision uint64, protocol string, log *slog.Logger, hub *subscriptionHub) *sessionSubscriptions {
	s := &sessionSubscriptions{server: server, generation: generation, revision: revision, protocol: protocol,
		modern: protocol >= inputRoundsProtocol, log: log, hub: hub, ctx: ctx, client: cs, opened: time.Now().UTC(),
		desired: map[string]bool{}, records: map[string]*subscription{}, held: map[string]bool{}, notified: map[string]bool{}}
	if state := cs.InitializeResult(); state != nil && state.Capabilities != nil && state.Capabilities.Resources != nil {
		s.offered = state.Capabilities.Resources.Subscribe
	}
	return s
}

// want replaces the uris wanted on this session. It never touches the
// network: asks and drops run on the session's own reconcile goroutine.
func (s *sessionSubscriptions) want(uris []string) {
	if s == nil {
		return
	}
	now := time.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended {
		return
	}
	s.desired = make(map[string]bool, len(uris))
	for _, uri := range uris {
		s.desired[uri] = true
	}
	if !s.offered {
		for _, uri := range uris {
			if !s.notified[uri] {
				s.notified[uri] = true
				s.log.Info("mcp client resource subscription not listening", s.fields(uri, "state", seam.MCPSubscriptionNotListening,
					"cause", seam.MCPSubscriptionCauseNotOffered, "decision", "not_asked")...)
			}
		}
		return
	}
	for uri, rec := range s.records {
		if !s.desired[uri] {
			stopTimer(rec)
			s.drops = append(s.drops, subscriptionDrop{uri: uri, accepted: rec.state == seam.MCPSubscriptionListening || !rec.pending})
			delete(s.records, uri)
		}
	}
	asks := 0
	for _, uri := range uris {
		rec := s.records[uri]
		if rec != nil && rec.state != seam.MCPSubscriptionNotListening {
			continue
		}
		stopTimer(rec)
		s.attempts++
		s.records[uri] = &subscription{state: seam.MCPSubscriptionRequested, observed: now, asked: time.Now(), attempt: s.attempts, pending: true}
		asks++
	}
	if (asks > 0 || len(s.drops) > 0) && !s.running {
		s.running = true
		go s.run()
	}
}

// run works through pending drops and asks until none are left.
func (s *sessionSubscriptions) run() {
	for {
		s.mu.Lock()
		drops := s.drops
		s.drops = nil
		type ask struct {
			uri     string
			attempt uint64
			held    bool
		}
		var asks []ask
		for uri, rec := range s.records {
			if rec.pending {
				rec.pending = false
				asks = append(asks, ask{uri: uri, attempt: rec.attempt, held: s.held[uri]})
			}
		}
		if s.ended || (len(drops) == 0 && len(asks) == 0) {
			s.running = false
			s.mu.Unlock()
			return
		}
		s.mu.Unlock()
		for _, d := range drops {
			s.drop(d)
		}
		for _, a := range asks {
			s.ask(a.uri, a.attempt, a.held)
		}
	}
}

func (s *sessionSubscriptions) ask(uri string, attempt uint64, held bool) {
	ctx, cancel := context.WithTimeout(s.ctx, subscriptionAckWindow)
	defer cancel()
	if s.modern && held {
		// The SDK keeps one listen per uri and treats a second Subscribe as a
		// no-op, so an ask after an ended listen first releases the old one.
		_ = s.client.Unsubscribe(ctx, &mcp.UnsubscribeParams{URI: uri})
	}
	started := time.Now()
	err := s.client.Subscribe(ctx, &mcp.SubscribeParams{URI: uri})
	elapsed := time.Since(started).Milliseconds()
	s.mu.Lock()
	if s.modern {
		s.held[uri] = true
	}
	rec := s.records[uri]
	current := rec != nil && rec.attempt == attempt && !s.ended
	if err != nil {
		cause := "listen_refused: " + subscriptionCause(err)
		if current && rec.state == seam.MCPSubscriptionRequested {
			s.setLocked(rec, seam.MCPSubscriptionNotListening, cause)
		}
		s.mu.Unlock()
		s.moved.note("subscription_refused")
		s.log.Info("mcp client resource subscription not listening", s.fields(uri, "state", seam.MCPSubscriptionNotListening,
			"cause", cause, "elapsed_ms", elapsed, "current_attempt", current)...)
		return
	}
	if !s.modern {
		if current {
			s.setLocked(rec, seam.MCPSubscriptionListening, "")
		}
		s.mu.Unlock()
		s.moved.note("subscription_listening")
		s.log.Info("mcp client resource subscribed", s.fields(uri, "outcome", "accepted", "elapsed_ms", elapsed)...)
		s.log.Info("mcp client resource subscription acknowledged", s.fields(uri, "state", seam.MCPSubscriptionListening,
			"acknowledged_by", "resources/subscribe result", "current_attempt", current)...)
		return
	}
	state := "superseded"
	if current {
		state = rec.state
		if rec.state == seam.MCPSubscriptionRequested {
			rec.timer = time.AfterFunc(subscriptionAckWindow, func() { s.ackTimedOut(uri, attempt) })
		}
	}
	s.mu.Unlock()
	// The SDK returned without an answer: the acknowledgement decides. The
	// transport may already have seen the listen refused or acknowledged.
	s.log.Info("mcp client resource subscribed", s.fields(uri, "outcome", "listen_sent", "state_now", state, "elapsed_ms", elapsed,
		"awaiting", "notifications/subscriptions/acknowledged", "ack_window_ms", subscriptionAckWindow.Milliseconds())...)
}

func (s *sessionSubscriptions) drop(d subscriptionDrop) {
	ctx, cancel := context.WithTimeout(s.ctx, subscriptionAckWindow)
	defer cancel()
	var err error
	sent := false
	if s.modern {
		s.mu.Lock()
		held := s.held[d.uri]
		delete(s.held, d.uri)
		s.mu.Unlock()
		if held {
			sent, err = true, s.client.Unsubscribe(ctx, &mcp.UnsubscribeParams{URI: d.uri})
		}
	} else if d.accepted {
		sent, err = true, s.client.Unsubscribe(ctx, &mcp.UnsubscribeParams{URI: d.uri})
	}
	outcome := "released"
	if !sent {
		outcome = "nothing_held"
	} else if err != nil {
		outcome = "failed"
	}
	s.log.Info("mcp client resource unsubscribed", s.fields(d.uri, "cause", "no_longer_wanted", "outcome", outcome,
		"error_cause", subscriptionCause(err))...)
}

func (s *sessionSubscriptions) ackTimedOut(uri string, attempt uint64) {
	s.mu.Lock()
	rec := s.records[uri]
	if s.ended || rec == nil || rec.attempt != attempt || rec.state != seam.MCPSubscriptionRequested {
		s.mu.Unlock()
		return
	}
	s.setLocked(rec, seam.MCPSubscriptionNotListening, seam.MCPSubscriptionCauseNoAcknowledge)
	s.mu.Unlock()
	s.moved.note("subscription_no_acknowledgement")
	s.log.Info("mcp client resource subscription not listening", s.fields(uri, "state", seam.MCPSubscriptionNotListening,
		"cause", seam.MCPSubscriptionCauseNoAcknowledge, "ack_window_ms", subscriptionAckWindow.Milliseconds())...)
}

// setLocked moves one record to a new state; s.mu is held.
func (s *sessionSubscriptions) setLocked(rec *subscription, state, cause string) {
	stopTimer(rec)
	rec.state, rec.cause, rec.observed = state, cause, time.Now().UTC()
}

func stopTimer(rec *subscription) {
	if rec != nil && rec.timer != nil {
		rec.timer.Stop()
		rec.timer = nil
	}
}
