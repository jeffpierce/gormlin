package teams

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// AgentPost is what an agent's post did.
type AgentPost struct {
	MessageID   string
	ChannelID   string
	ChannelName string
	Woken       []string // display names of the members whose wake was queued
	Failed      []string // "name: cause" for the members that could not be woken
	Hop         int
	MaxHops     int
}

// findChannel returns the channel an agent named by id or by name (active
// channels only for a name).
func (s *Store) findChannel(ref string) (NamedChannel, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadChannelsLocked(); err != nil {
		return NamedChannel{}, "", err
	}
	key := unicodeFoldKey(strings.TrimPrefix(strings.TrimSpace(ref), "#"))
	for _, r := range s.channels.recs {
		if r.ch.ChannelID == ref || (r.ch.State == NamedChannelActive && unicodeFoldKey(r.ch.Name) == key) {
			return copyChannel(r.ch), r.principal, nil
		}
	}
	return NamedChannel{}, "", fmt.Errorf("%w: no channel is named or identified %q", ErrChannelMissing, ref)
}

// PostAsAgent adds an agent's text to a team channel as that agent's post and
// wakes the other members. The agent must be a member. Each such post uses a
// hop of the channel's agent chain (MaxAgentHops).
func (a *Authority) PostAsAgent(ctx context.Context, agentID, channelRef, body string) (AgentPost, error) {
	if a == nil || a.store == nil || a.directory == nil || a.qualifyRouteModel == nil {
		return AgentPost{}, fmt.Errorf("teams: authority unavailable")
	}
	log := a.log.With("module", "teams", "agent_id", agentID)
	if agentID == "" || strings.TrimSpace(body) == "" || strings.TrimSpace(channelRef) == "" {
		return AgentPost{}, fmt.Errorf("teams: a post needs a channel and text")
	}
	if len([]byte(body)) > 8192 {
		return AgentPost{}, ErrBodyTooLarge
	}
	channel, owner, err := a.store.findChannel(channelRef)
	if err != nil {
		log.Info("teams.agent_post_refused", "receipt", true, "channel", channelRef, "cause", err.Error())
		return AgentPost{}, err
	}
	log = log.With("channel_id", channel.ChannelID)
	if channel.State != NamedChannelActive {
		log.Info("teams.agent_post_refused", "receipt", true, "cause", "channel archived")
		return AgentPost{}, ErrChannelArchived
	}
	if !slices.Contains(channel.MemberAgentIDs, agentID) {
		log.Info("teams.agent_post_refused", "receipt", true, "cause", "not a member", "members", len(channel.MemberAgentIDs))
		return AgentPost{}, fmt.Errorf("%w: the operator has not assigned you to %q", ErrNotMember, channel.Name)
	}
	directory, err := a.directory.Snapshot(ctx)
	if err != nil {
		return AgentPost{}, err
	}
	names := make(map[string]string, len(directory.Members))
	for _, member := range directory.Members {
		names[member.StandingAgentID] = member.DisplayName
	}
	poster := names[agentID]
	if poster == "" {
		poster = agentID
	}
	others := slices.DeleteFunc(slices.Clone(channel.MemberAgentIDs), func(id string) bool { return id == agentID })
	if len(others) == 0 {
		return AgentPost{}, fmt.Errorf("%w: you are the only member of %q", ErrNoRecipients, channel.Name)
	}
	route, hop, notice, err := a.store.takeHop(channel.ChannelID, agentID)
	if err != nil {
		if notice {
			if noteErr := a.store.appendNotice(owner, channel, chainLimitNotice(poster)); noteErr != nil {
				log.Warn("teams.notice_failed", "cause", noteErr.Error(), "effect", "chain-limit notice missing from the channel")
			}
		}
		return AgentPost{}, fmt.Errorf("%w (at most %d agent posts follow one operator post)", err, MaxAgentHops)
	}
	qualified, _, qualErr := a.qualifyRouteModel(ctx, seam.ConfigRevisionInt(int64(directory.ConfigRevision)), route)
	if qualErr != nil {
		a.store.refundHop(channel.ChannelID)
		return AgentPost{}, fmt.Errorf("teams: the model route chosen for this channel is no longer usable: %w", qualErr)
	}
	recipients := recipientsForAssigned(others, directory.Members, qualified)
	req := MessageRequest{CommandID: newCommandID(), SenderID: agentID, OwnerID: owner, Channel: ChannelTeam, ChannelID: channel.ChannelID,
		Body: body, WakeText: wakeText(channel.Name, poster, body)}
	message, deliveries, err := a.store.AdmitChannelSnapshot(ctx, req, recipients, channel.Revision, others)
	if err != nil {
		a.store.refundHop(channel.ChannelID)
		log.Warn("teams.agent_post_refused", "cause", err.Error(), "effect", "agent post not delivered")
		return AgentPost{}, err
	}
	result := AgentPost{MessageID: message.MessageID, ChannelID: channel.ChannelID, ChannelName: channel.Name, Hop: hop, MaxHops: MaxAgentHops}
	for _, delivery := range deliveries {
		name := names[delivery.TargetAgentID]
		if name == "" {
			name = delivery.TargetAgentID
		}
		if delivery.State == DeliveryFailed {
			result.Failed = append(result.Failed, name+": "+delivery.Error)
		} else {
			result.Woken = append(result.Woken, name)
		}
	}
	log.Info("teams.agent_post", "message_id", message.MessageID, "hop", hop, "max_hops", MaxAgentHops, "woken", len(result.Woken), "failed", len(result.Failed))
	return result, nil
}

// wakeText is what a woken member reads: where the post is and who made it.
func wakeText(channelName, poster, body string) string {
	return fmt.Sprintf("Team channel #%s. %s posted:\n\n%s\n\nYour reply is posted to the channel as yours. To post again in this channel later, use the teams tool.", channelName, poster, body)
}

// PostAsAgent is the agent tool's entry point.
func (h *Host) PostAsAgent(ctx context.Context, agentID, channelRef, body string) (AgentPost, error) {
	if h == nil || h.authority == nil {
		return AgentPost{}, fmt.Errorf("teams: authority unavailable")
	}
	return h.authority.PostAsAgent(ctx, agentID, channelRef, body)
}
