package mcpclient

import (
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
)

// The read side of a session's subscriptions: its account of one want, the
// acknowledged count, and the fields every subscription receipt carries.

// stateOf is this session's account of one want.
func (s *sessionSubscriptions) stateOf(w seam.MCPResourceWant) seam.MCPResourceSubscriptionState {
	st := seam.MCPResourceSubscriptionState{Server: w.Server, URI: w.URI, Generation: s.generation, State: seam.MCPSubscriptionNotListening}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch rec := s.records[w.URI]; {
	case s.ended:
		st.Cause, st.ObservedAt = seam.MCPSubscriptionCauseDisconnected, s.endedAt
	case !s.offered:
		st.Cause, st.ObservedAt = seam.MCPSubscriptionCauseNotOffered, s.opened
	case rec == nil:
		// Wanted a moment ago and not yet handed to this session.
		st.State, st.ObservedAt = seam.MCPSubscriptionRequested, time.Now().UTC()
	default:
		st.State, st.Cause, st.ObservedAt = rec.state, rec.cause, rec.observed
	}
	return st
}

// listening is how many subscriptions the server acknowledged on this session.
func (s *sessionSubscriptions) listening() int {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended {
		return 0
	}
	n := 0
	for _, rec := range s.records {
		if rec.state == seam.MCPSubscriptionListening {
			n++
		}
	}
	return n
}

func (s *sessionSubscriptions) fields(uri string, extra ...any) []any {
	args := []any{"module", "mcp.client", "receipt", true, "server", s.server, "generation", s.generation, "config_revision", s.revision}
	args = append(args, uriFields(uri)...)
	args = append(args, "protocol_version", s.protocol)
	return append(args, extra...)
}

// subscriptionCause names a failed ask without the server's own words: a
// JSON-RPC refusal by its code, anything else by safeCause.
func subscriptionCause(err error) string {
	if err == nil {
		return ""
	}
	var rpc *jsonrpc.Error
	if errors.As(err, &rpc) {
		return fmt.Sprintf("jsonrpc_error_%d", rpc.Code)
	}
	return safeCause(err)
}
