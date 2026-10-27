package teams

import (
	"context"
	"fmt"
	"time"
)

func validateCoordinates(channel ChannelKind, target, channelID string, before, after int64, limit int) error {
	if !channel.Valid() || before < 0 || after < 0 || (before != 0 && after != 0) || limit < 1 || limit > 100 {
		return fmt.Errorf("teams: invalid history coordinate")
	}
	switch channel {
	case ChannelBroadcast:
		if target != "" || channelID != "" {
			return ErrUnexpectedTarget
		}
	case ChannelAgent:
		if target == "" {
			return ErrMissingTarget
		}
		if channelID != "" {
			return ErrUnexpectedTarget
		}
	case ChannelTeam:
		if target != "" || channelID == "" {
			return ErrInvalidChannel
		}
	}
	return nil
}

// summaryLocked computes one destination's read position and unread count. An
// activity is acknowledged when the read activity position passed it, or when
// it is a message's admission and the read message position reached that
// message. A principal's own admissions are never unread.
func (s *Store) summaryLocked(principalID string, key destKey) ActivitySummary {
	row := ActivitySummary{Channel: key.kind, TargetAgentID: key.target, ChannelID: key.channel}
	d, ok := s.dests[key]
	if !ok {
		return row
	}
	read := d.reads[principalID]
	row.ReadSequence, row.ReadActivitySequence = read.seq, read.activitySeq
	if n := len(d.activity); n > 0 {
		row.LatestActivitySequence = d.activity[n-1].seq
	}
	unread := map[string]bool{}
	for _, a := range d.activity {
		m := s.msgs[a.messageID].m
		if a.seq <= read.activitySeq || (a.kind == "admitted" && m.Sequence <= read.seq) {
			continue
		}
		if m.SenderID == principalID && a.kind == "admitted" {
			continue
		}
		unread[a.messageID] = true
	}
	row.UnreadCount = int64(len(unread))
	return row
}

func (s *Store) activitySummariesLocked(principalID string, destinations []Member, named []NamedChannel) []ActivitySummary {
	out := make([]ActivitySummary, 0, len(destinations)+len(named)+1)
	out = append(out, s.summaryLocked(principalID, destKey{kind: ChannelBroadcast}))
	for _, member := range destinations {
		if member.StandingAgentID != "" {
			out = append(out, s.summaryLocked(principalID, destKey{kind: ChannelAgent, target: member.StandingAgentID}))
		}
	}
	for _, channel := range named {
		out = append(out, s.summaryLocked(principalID, destKey{kind: ChannelTeam, channel: channel.ChannelID}))
	}
	return out
}

type MarkReadResult struct{ Sequence, ActivitySequence int64 }

// MarkReadBound moves a principal's read positions forward (never back) and
// appends the new position to the destination transcript.
func (s *Store) MarkReadBound(ctx context.Context, principalID string, channel ChannelKind, target string, sequence, activitySequence int64, channelIDs ...string) (MarkReadResult, error) {
	channelID := firstChannelID(channelIDs)
	if s == nil || s.ledger == nil || principalID == "" || validateCoordinates(channel, target, channelID, 0, 0, 100) != nil || sequence < 0 || activitySequence < 0 {
		return MarkReadResult{}, fmt.Errorf("teams: invalid read coordinate")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(); err != nil {
		return MarkReadResult{}, err
	}
	d := s.destLocked(destKey{channel, target, channelID})
	if sequence > int64(len(d.messages)) {
		return MarkReadResult{}, fmt.Errorf("teams: message read bound is not this destination")
	}
	if activitySequence > int64(len(d.activity)) {
		return MarkReadResult{}, fmt.Errorf("teams: activity read bound is not this destination")
	}
	cur := d.reads[principalID]
	if sequence > cur.seq || activitySequence > cur.activitySeq {
		if len(d.messages) == 0 {
			return MarkReadResult{}, nil
		}
		line := transcriptLine{Kind: lineRead, PrincipalID: principalID, Sequence: max(sequence, cur.seq), ActivitySequence: max(activitySequence, cur.activitySeq), At: time.Now().UTC()}
		if err := s.appendLocked(d, line); err != nil {
			return MarkReadResult{}, err
		}
		s.log.Debug("teams.read_moved", "channel", channel, "target_agent_id", target, "channel_id", channelID, "sequence", line.Sequence, "activity_sequence", line.ActivitySequence)
	}
	cur = d.reads[principalID]
	return MarkReadResult{Sequence: cur.seq, ActivitySequence: cur.activitySeq}, nil
}

func (s *Store) activitySummaries(ctx context.Context, principalID string, destinations []Member) ([]ActivitySummary, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(); err != nil {
		return nil, err
	}
	named, err := s.allChannelsLocked(principalID)
	if err != nil {
		return nil, err
	}
	return s.activitySummariesLocked(principalID, destinations, named), nil
}
