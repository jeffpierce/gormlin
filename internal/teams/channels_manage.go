package teams

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ManageChannel applies one channel command to a copy of the channel list,
// saves the whole "teams" section, and only then makes the change visible. A
// command is not remembered: sending it again applies it again (an assign or
// remove that already holds is reported as unchanged).
func (s *Store) ManageChannel(ctx context.Context, principalID string, command ChannelCommand) (ChannelMutation, error) {
	if s == nil || s.homes == nil || principalID == "" {
		return ChannelMutation{}, fmt.Errorf("teams: channel authority unavailable")
	}
	canonical, err := canonicalChannelCommand(command)
	if err != nil {
		return ChannelMutation{}, err
	}
	s.mu.Lock()
	defer s.release()
	if err = s.loadChannelsLocked(); err != nil {
		return ChannelMutation{}, err
	}
	next := make([]*channelRec, len(s.channels.recs))
	for i, r := range s.channels.recs {
		next[i] = &channelRec{principal: r.principal, ch: copyChannel(r.ch)}
	}
	now := time.Now().UTC()
	var target *channelRec
	disposition := canonical.Action
	if canonical.Action == "create" {
		var sequence int64
		for _, r := range next {
			if r.principal == principalID {
				sequence = max(sequence, r.ch.Sequence)
				if r.ch.State == NamedChannelActive && unicodeFoldKey(r.ch.Name) == unicodeFoldKey(canonical.Name) {
					return ChannelMutation{}, ErrChannelConflict
				}
			}
		}
		target = &channelRec{principal: principalID, ch: NamedChannel{ChannelID: string(seam.NewOpaqueID()), Sequence: sequence + 1, Name: canonical.Name,
			State: NamedChannelActive, Revision: 1, MemberAgentIDs: []string{}, CreatedAt: now, UpdatedAt: now}}
		next = append(next, target)
		disposition = "created"
	} else {
		for _, r := range next {
			if r.principal == principalID && r.ch.ChannelID == canonical.ChannelID {
				target = r
			}
		}
		if target == nil {
			return ChannelMutation{}, ErrChannelMissing
		}
		if disposition, err = applyChannelCommand(&target.ch, canonical); err != nil {
			return ChannelMutation{}, err
		}
		if disposition == "renamed" || disposition == "unarchived" {
			for _, r := range next {
				if r != target && r.principal == principalID && r.ch.State == NamedChannelActive && unicodeFoldKey(r.ch.Name) == unicodeFoldKey(target.ch.Name) {
					return ChannelMutation{}, ErrChannelConflict
				}
			}
		}
		if disposition != "unchanged" {
			target.ch.Revision++
			target.ch.UpdatedAt = now
		}
	}
	if disposition != "unchanged" {
		if err = s.persistChannelsLocked(next); err != nil {
			return ChannelMutation{}, err
		}
		s.channels.recs = next
		s.dirty = true
		s.channels.catalogRev[principalID]++
		s.log.Info("teams.channel_changed", "channel_id", target.ch.ChannelID, "action", canonical.Action, "disposition", disposition,
			"channel_revision", target.ch.Revision, "catalog_revision", s.channels.catalogRev[principalID], "command_id", canonical.CommandID)
	}
	return ChannelMutation{CommandID: canonical.CommandID, Channel: copyChannel(target.ch), Disposition: disposition}, nil
}

func applyChannelCommand(channel *NamedChannel, command canonicalCommand) (string, error) {
	if command.Action == "archive" && channel.State == NamedChannelArchived || command.Action == "unarchive" && channel.State == NamedChannelActive {
		return "unchanged", nil
	}
	has := slices.Contains(channel.MemberAgentIDs, command.StandingAgentID)
	switch command.Action {
	case "rename":
		if channel.State != NamedChannelActive {
			return "", ErrChannelArchived
		}
		if channel.Name == command.Name {
			return "unchanged", nil
		}
		channel.Name = command.Name
		return "renamed", nil
	case "archive":
		channel.State = NamedChannelArchived
		return "archived", nil
	case "unarchive":
		channel.State = NamedChannelActive
		return "unarchived", nil
	case "assign":
		if has {
			return "unchanged", nil
		}
		if channel.State != NamedChannelActive {
			return "", ErrChannelArchived
		}
		channel.MemberAgentIDs = append(channel.MemberAgentIDs, command.StandingAgentID)
		sort.Strings(channel.MemberAgentIDs)
		return "assigned", nil
	case "remove":
		if !has {
			return "unchanged", nil
		}
		if channel.State != NamedChannelActive {
			return "", ErrChannelArchived
		}
		channel.MemberAgentIDs = slices.DeleteFunc(channel.MemberAgentIDs, func(id string) bool { return id == command.StandingAgentID })
		return "removed", nil
	default:
		return "", ErrChannelValidation
	}
}
