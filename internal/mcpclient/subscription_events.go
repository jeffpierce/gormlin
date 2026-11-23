package mcpclient

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// What a server says about this session's subscriptions, and what the
// transport observes of them. Each arrives on an SDK or transport goroutine
// and only updates records and logs; none of it blocks on the network.

const subscriptionsAcknowledged = "notifications/subscriptions/acknowledged"

// acknowledgements is a receiving middleware that sees the server's
// notifications/subscriptions/acknowledged before the SDK's own (empty)
// handler. Its params name the resource uris the server agreed to.
func acknowledgements(onAck func(uris []string)) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if method == subscriptionsAcknowledged && req != nil {
				if params, ok := req.GetParams().(*mcp.SubscriptionsAcknowledgedParams); ok && params != nil {
					if uris := params.Notifications.ResourceSubscriptions; len(uris) > 0 {
						onAck(uris)
					}
				}
			}
			return next(ctx, method, req)
		}
	}
}

// acknowledged marks each named uri listening. A late acknowledgement after
// the window still counts: the server is listening.
func (s *sessionSubscriptions) acknowledged(uris []string) {
	if s == nil {
		return
	}
	type ack struct {
		uri, was string
		waited   int64
	}
	var acks []ack
	var unknown []string
	s.mu.Lock()
	for _, uri := range uris {
		rec := s.records[uri]
		switch {
		case s.ended || rec == nil:
			unknown = append(unknown, uri)
		case rec.state == seam.MCPSubscriptionRequested || rec.cause == seam.MCPSubscriptionCauseNoAcknowledge:
			acks = append(acks, ack{uri: uri, was: rec.state, waited: time.Since(rec.asked).Milliseconds()})
			s.setLocked(rec, seam.MCPSubscriptionListening, "")
		}
	}
	s.mu.Unlock()
	if len(acks) > 0 {
		s.moved.note("subscription_acknowledged")
	}
	for _, a := range acks {
		s.log.Info("mcp client resource subscription acknowledged", s.fields(a.uri, "state", seam.MCPSubscriptionListening,
			"acknowledged_by", subscriptionsAcknowledged, "previous_state", a.was, "waited_ms", a.waited)...)
	}
	for _, uri := range unknown {
		s.log.Debug("mcp client resource subscription acknowledged for no current ask", s.fields(uri)...)
	}
}

// listenEnded applies what the transport saw of one subscriptions/listen
// request: it was refused, or its stream ended. began is when that request
// was sent; an ask made after it is a newer listen and is left alone.
func (s *sessionSubscriptions) listenEnded(uris []string, began time.Time, cause string) {
	if s == nil {
		return
	}
	var changed []string
	s.mu.Lock()
	for _, uri := range uris {
		rec := s.records[uri]
		if s.ended || rec == nil || began.Before(rec.asked) {
			continue
		}
		if rec.state == seam.MCPSubscriptionRequested || rec.state == seam.MCPSubscriptionListening {
			s.setLocked(rec, seam.MCPSubscriptionNotListening, cause)
			changed = append(changed, uri)
		}
	}
	s.mu.Unlock()
	if len(changed) > 0 {
		s.moved.note("subscription_listen_ended")
	}
	for _, uri := range changed {
		s.log.Info("mcp client resource subscription not listening", s.fields(uri, "state", seam.MCPSubscriptionNotListening,
			"cause", cause, "observed_by", "transport")...)
	}
}

// sessionEnded is called once the SDK session's connection has ended, for
// any reason (retired, closed, or the transport failed).
func (s *sessionSubscriptions) sessionEnded() {
	if s == nil {
		return
	}
	var active []string
	s.mu.Lock()
	if s.ended {
		s.mu.Unlock()
		return
	}
	s.ended, s.endedAt = true, time.Now().UTC()
	for uri, rec := range s.records {
		stopTimer(rec)
		if rec.state != seam.MCPSubscriptionNotListening {
			active = append(active, uri)
		}
	}
	s.mu.Unlock()
	s.moved.note("session_ended") // the listening count is now 0
	for _, uri := range active {
		s.log.Info("mcp client resource subscription not listening", s.fields(uri, "state", seam.MCPSubscriptionNotListening,
			"cause", seam.MCPSubscriptionCauseDisconnected, "observed_by", "session_ended")...)
	}
}

// updated hands one notifications/resources/updated to the manager's sink
// without blocking the SDK goroutine that called it.
func (s *sessionSubscriptions) updated(req *mcp.ResourceUpdatedNotificationRequest) {
	if s == nil || req == nil || req.Params == nil {
		return
	}
	uri := req.Params.URI
	s.mu.Lock()
	wanted := s.desired[uri]
	s.mu.Unlock()
	update := seam.MCPResourceUpdate{Server: s.server, URI: uri, Generation: s.generation, ObservedAt: time.Now().UTC()}
	outcome, depth := s.hub.offer(update)
	fields := s.fields(uri, "outcome", outcome, "wanted", wanted, "queue_depth", depth, "queue_capacity", resourceUpdateQueue)
	if outcome == "dropped" {
		s.hub.warnDropped(s.log, fields)
		return
	}
	s.log.Info("mcp client resource updated", fields...)
}
