package teams

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"time"
)

// Named channels (names, members, archived state) are the settings.json
// "teams" section. The revision tokens are per process: they start at 1 when
// the section is read and count mutations until the process ends; they exist
// only so a stale page or a racing send is refused.
const channelsSection = "teams"

type savedChannel struct {
	ChannelID   string            `json:"channel_id"`
	PrincipalID string            `json:"principal_id"`
	Sequence    int64             `json:"sequence"`
	Name        string            `json:"name"`
	State       NamedChannelState `json:"state"`
	CreatedAt   time.Time         `json:"created_at"`
	UpdatedAt   time.Time         `json:"updated_at"`
	Members     []string          `json:"members"`
}

type teamsDoc struct {
	Channels []savedChannel `json:"channels"`
}

type channelRec struct {
	principal string
	ch        NamedChannel
}

type channelState struct {
	loaded     bool
	recs       []*channelRec
	catalogRev map[string]int64
}

func (s *Store) loadChannelsLocked() error {
	if s.channels.loaded {
		return nil
	}
	var doc teamsDoc
	found, err := s.homes.Settings.Read(channelsSection, &doc)
	if err != nil {
		return fmt.Errorf("teams: read saved channels: %w", err)
	}
	s.channels.recs, s.channels.catalogRev = nil, map[string]int64{}
	for _, saved := range doc.Channels {
		members := append([]string{}, saved.Members...)
		sort.Strings(members)
		s.channels.recs = append(s.channels.recs, &channelRec{principal: saved.PrincipalID, ch: NamedChannel{
			ChannelID: saved.ChannelID, Sequence: saved.Sequence, Name: saved.Name, State: saved.State, Revision: 1,
			MemberAgentIDs: members, CreatedAt: saved.CreatedAt, UpdatedAt: saved.UpdatedAt}})
	}
	s.channels.loaded = true
	s.log.Info("teams.channels_loaded", "found", found, "channels", len(doc.Channels))
	return nil
}

func (s *Store) persistChannelsLocked(recs []*channelRec) error {
	doc := teamsDoc{Channels: make([]savedChannel, 0, len(recs))}
	for _, r := range recs {
		doc.Channels = append(doc.Channels, savedChannel{ChannelID: r.ch.ChannelID, PrincipalID: r.principal, Sequence: r.ch.Sequence,
			Name: r.ch.Name, State: r.ch.State, CreatedAt: r.ch.CreatedAt, UpdatedAt: r.ch.UpdatedAt, Members: r.ch.MemberAgentIDs})
	}
	if err := s.homes.Settings.Write(channelsSection, doc); err != nil {
		return fmt.Errorf("teams: save channels: %w", err)
	}
	return nil
}

func (s *Store) channelLocked(principal, id string) (*channelRec, error) {
	if err := s.loadChannelsLocked(); err != nil {
		return nil, err
	}
	for _, r := range s.channels.recs {
		if r.principal == principal && r.ch.ChannelID == id {
			return r, nil
		}
	}
	return nil, ErrChannelMissing
}

func copyChannel(c NamedChannel) NamedChannel {
	c.MemberAgentIDs = append([]string{}, c.MemberAgentIDs...)
	return c
}

func (s *Store) allChannelsLocked(principal string) ([]NamedChannel, error) {
	if err := s.loadChannelsLocked(); err != nil {
		return nil, err
	}
	var out []NamedChannel
	for _, r := range s.channels.recs {
		if r.principal == principal {
			out = append(out, copyChannel(r.ch))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Sequence < out[j].Sequence })
	return out, nil
}

func (s *Store) GetChannel(ctx context.Context, principalID, channelID string) (NamedChannel, error) {
	if s == nil || s.homes == nil || principalID == "" || channelID == "" {
		return NamedChannel{}, ErrChannelMissing
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.channelLocked(principalID, channelID)
	if err != nil {
		return NamedChannel{}, err
	}
	return copyChannel(r.ch), nil
}

func (s *Store) ListChannels(ctx context.Context, principalID string, after int64, limit int, includeArchived bool) (ChannelList, error) {
	if s == nil || s.homes == nil || principalID == "" || after < 0 {
		return ChannelList{}, ErrChannelValidation
	}
	if limit == 0 {
		limit = 100
	}
	if limit < 1 || limit > 100 {
		return ChannelList{}, ErrChannelValidation
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.allChannelsLocked(principalID)
	if err != nil {
		return ChannelList{}, err
	}
	result := ChannelList{Revision: s.channels.catalogRev[principalID], Channels: make([]NamedChannel, 0, limit)}
	for _, c := range all {
		if c.Sequence <= after || (!includeArchived && c.State != NamedChannelActive) {
			continue
		}
		if len(result.Channels) == limit {
			result.HasMore = true
			break
		}
		result.Channels = append(result.Channels, c)
	}
	if result.HasMore && len(result.Channels) > 0 {
		next := result.Channels[len(result.Channels)-1].Sequence
		result.NextAfterSequence = &next
	}
	return result, nil
}

// validateNamedAdmissionLocked proves the sender still sees the channel and the
// exact member set the recipients were resolved from.
func (s *Store) validateNamedAdmissionLocked(request MessageRequest, recipients []Recipient, revision int64, memberIDs []string) error {
	if request.SenderID == "" || request.ChannelID == "" || revision < 1 {
		return ErrChannelMissing
	}
	owner := request.OwnerID
	if owner == "" {
		owner = request.SenderID
	}
	r, err := s.channelLocked(owner, request.ChannelID)
	if err != nil {
		return err
	}
	if r.ch.State != NamedChannelActive {
		return ErrChannelArchived
	}
	// An agent's post goes to every member but the poster.
	expected := slices.DeleteFunc(append([]string{}, r.ch.MemberAgentIDs...), func(id string) bool { return id == request.SenderID })
	if len(expected) != len(memberIDs) || len(memberIDs) != len(recipients) || !slices.Equal(expected, memberIDs) {
		return ErrStaleChannel
	}
	for i, id := range memberIDs {
		if recipients[i].AgentID != id {
			return ErrStaleChannel
		}
	}
	return nil
}
