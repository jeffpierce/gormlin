package teams

import (
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// MaxAgentHops is how many agent posts one operator post can set off in a
// channel. The count starts at zero on every operator post and each agent post
// that wakes other members uses one hop. The post after the last hop is
// refused and the channel gets a notice, so two agents cannot wake each other
// without end.
const MaxAgentHops = 6

// NoticeSender is the sender of a line Teams writes into a channel itself.
const NoticeSender = "teams"

const replyCommandPrefix = "reply:"

// chain is the agent-post state of one channel: the model route the operator's
// last post chose (agent posts wake their recipients with it) and the hops used.
type chain struct {
	route   seam.RouteModelIntent
	hops    int
	noticed bool
}

// startChain is called for every operator post to a channel.
func (s *Store) startChain(channelID string, route seam.RouteModelIntent) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.chains[channelID] = &chain{route: route}
	s.log.Debug("teams.chain_started", "channel_id", channelID, "max_hops", MaxAgentHops)
}

// takeHop uses one hop for an agent post. It returns the route to wake with and
// the hop number, or an error saying why the post may not wake anyone.
func (s *Store) takeHop(channelID, agentID string) (seam.RouteModelIntent, int, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.chains[channelID]
	if !ok {
		return seam.RouteModelIntent{}, 0, false, ErrNoChainRoute
	}
	if c.hops >= MaxAgentHops {
		first := !c.noticed
		c.noticed = true
		if first {
			s.log.Info("teams.chain_bound_reached", "receipt", true, "channel_id", channelID, "agent_id", agentID, "hops", c.hops, "max_hops", MaxAgentHops)
		} else {
			s.log.Debug("teams.chain_bound_reached", "channel_id", channelID, "agent_id", agentID, "hops", c.hops, "max_hops", MaxAgentHops)
		}
		return seam.RouteModelIntent{}, c.hops, first, ErrChainLimit
	}
	c.hops++
	s.log.Debug("teams.chain_hop", "channel_id", channelID, "agent_id", agentID, "hop", c.hops, "max_hops", MaxAgentHops)
	return c.route, c.hops, false, nil
}

// refundHop gives back a hop whose post was not admitted.
func (s *Store) refundHop(channelID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c, ok := s.chains[channelID]; ok && c.hops > 0 {
		c.hops--
	}
}

func chainLimitNotice(agentName string) string {
	return fmt.Sprintf("Agent-to-agent limit reached: %d agent posts since your last post. %s's post was not delivered to the other members. Post here to continue.", MaxAgentHops, agentName)
}

// recordOnly is a post that wakes nobody: a reply or a Teams notice.
func recordOnly(m *Message) bool {
	return m.SenderID == NoticeSender || strings.HasPrefix(m.CommandID, replyCommandPrefix)
}
